package secrets

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf16"
	"unicode/utf8"

	"cc-resume/internal/safeio"
)

// Match is one detected secret: the byte span of its value in the scanned
// text, with the masked form and hash. It never holds the cleartext.
type Match struct {
	Rule       string
	Start, End int
	Masked     string
	Hash       string // hex HMAC-SHA256 of the value
}

// Finding is one distinct secret value within a file, with how often it
// occurs and where it first does.
type Finding struct {
	Rule   string `json:"rule"`
	Masked string `json:"masked"`
	Hash   string `json:"hash"`
	Count  int    `json:"count"`
	Line   int    `json:"line"`
	UUID   string `json:"uuid,omitempty"`
	Offset int    `json:"offset"`
}

// maxFindings bounds the distinct findings kept per file.
const maxFindings = 2000

// Mask hides most of a value: the first and last four characters of one that
// has at least 32, the first four and last two of one with 20 to 31, and
// nothing of a shorter one; fixed-label rules show only the label.
func Mask(rule, value string) string {
	for i := range Rules {
		if Rules[i].Name == rule && Rules[i].MaskAs != "" {
			return "«" + Rules[i].MaskAs + "»"
		}
	}
	switch n := len(value); {
	case n >= 32:
		return value[:4] + "…" + value[n-4:]
	case n >= 20:
		return value[:4] + "…" + value[n-2:]
	}
	return "«" + rule + "»"
}

// hashKey is the key of the value hashes set by SetHashKey; without one, a
// random per-process key is used, so hashes agree only within the process.
var hashKey atomic.Pointer[[]byte]

var processKey = sync.OnceValue(func() []byte {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		panic(err)
	}
	return k
})

// SetHashKey sets the key of the value hashes; nil restores the per-process key.
func SetHashKey(key []byte) {
	if key == nil {
		hashKey.Store(nil)
		return
	}
	k := append([]byte(nil), key...)
	hashKey.Store(&k)
}

// hashOf is the hex HMAC-SHA256 of v under the hash key.
func hashOf(v string) string {
	key := processKey()
	if p := hashKey.Load(); p != nil {
		key = *p
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(v))
	return hex.EncodeToString(mac.Sum(nil))
}

// asciiLower lowercases ASCII letters only, so byte offsets stay aligned
// with the input.
func asciiLower(s string) string {
	i := 0
	for i < len(s) && !(s[i] >= 'A' && s[i] <= 'Z') {
		i++
	}
	if i == len(s) {
		return s
	}
	b := []byte(s)
	for ; i < len(b); i++ {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

type candidate struct {
	rule       int
	start, end int
	value      string
}

// windowBudgetFactor bounds the bytes a windowed rule hands to its regexp per
// text, as a multiple of the text length (plus windowBudgetFloor), so dense
// keyword hits cannot make a scan quadratic.
const (
	windowBudgetFactor = 64
	windowBudgetFloor  = 1 << 20
)

// find is the reference matcher of the rule, one regexp run per text or per
// keyword window; the engine (engine.go) must return the same matches, which
// its tests check against this. A keyword hit that lies inside the span
// matched from an earlier hit of the same keyword is not tried again, and the
// regexp work of a windowed rule is bounded by windowBudgetFactor.
func (r *Rule) find(text, lower string) [][]int {
	if r.Window <= 0 {
		return r.Re.FindAllStringSubmatchIndex(text, -1)
	}
	var out [][]int
	budget := windowBudgetFactor*len(text) + windowBudgetFloor
	for _, kw := range r.Keywords {
		covered := 0 // end of the span matched from the previous hit
		for from := 0; from < len(lower); {
			i := strings.Index(lower[from:], kw)
			if i < 0 {
				break
			}
			pos := from + i
			from = pos + len(kw)
			if pos < covered {
				continue
			}
			win := text[pos:min(len(text), pos+r.Window)]
			if budget -= len(win); budget < 0 {
				return out
			}
			m := r.Re.FindStringSubmatchIndex(win)
			if m == nil || m[0] != 0 {
				continue
			}
			for j := range m {
				if m[j] >= 0 {
					m[j] += pos
				}
			}
			covered = m[1]
			out = append(out, m)
		}
	}
	return out
}

// Find returns the secrets in text ordered by position, without overlaps;
// where spans overlap the earlier rule wins.
func Find(text string) []Match { return findIn(text, nil) }

// findIn is Find restricted to the rules set in on; a nil on enables every
// rule. Disabled rules take no part in overlap resolution.
func findIn(text string, on map[string]bool) []Match {
	if len(text) < 8 {
		return nil
	}
	d := engine()
	hits := d.ix.find(text)
	var cands []candidate
	for ri := range Rules {
		r := &Rules[ri]
		if on != nil && !on[r.Name] {
			continue
		}
		e := &d.rules[ri]
		if !e.present(r, text, hits) {
			continue
		}
		for _, m := range e.find(r, text, hits, d.ix.words) {
			s, e := m[0], m[1]
			if r.Group > 0 {
				s, e = m[2*r.Group], m[2*r.Group+1]
			}
			if s < 0 {
				continue
			}
			if r.Validate != nil && !r.Validate(text, m) {
				continue
			}
			if r.Extend != nil {
				e = r.Extend(text, e)
			}
			cands = append(cands, candidate{rule: ri, start: s, end: e, value: text[s:e]})
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].start != cands[j].start {
			return cands[i].start < cands[j].start
		}
		return cands[i].rule < cands[j].rule
	})
	var out []Match
	last := 0
	for _, c := range cands {
		if c.start < last {
			continue
		}
		last = c.end
		name := Rules[c.rule].Name
		out = append(out, Match{Rule: name, Start: c.start, End: c.end, Masked: Mask(name, c.value), Hash: hashOf(c.value)})
	}
	return out
}

func anyContains(s string, subs []string) bool {
	for _, k := range subs {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// Highlight sentinels delimit a masked value in text returned by Redact;
// they are private-use runes that no transcript contains.
const (
	MarkOpen  = "\ue000"
	MarkClose = "\ue001"
)

// Redact replaces every secret in text with its masked form wrapped in
// MarkOpen and MarkClose.
func Redact(text string) string {
	ms := Find(text)
	if len(ms) == 0 {
		return text
	}
	var b strings.Builder
	last := 0
	for _, m := range ms {
		b.WriteString(text[last:m.Start])
		b.WriteString(MarkOpen + m.Masked + MarkClose)
		last = m.End
	}
	b.WriteString(text[last:])
	return b.String()
}

// aggregator folds matches into per-value findings.
type aggregator struct {
	byKey map[string]*Finding
	order []*Finding
}

func newAggregator() *aggregator { return &aggregator{byKey: map[string]*Finding{}} }

func (a *aggregator) add(m Match, line int, uuid string) {
	k := m.Rule + "|" + m.Hash
	if f := a.byKey[k]; f != nil {
		f.Count++
		return
	}
	if len(a.order) >= maxFindings {
		return
	}
	f := &Finding{Rule: m.Rule, Masked: m.Masked, Hash: m.Hash, Count: 1, Line: line, UUID: uuid, Offset: m.Start}
	a.byKey[k] = f
	a.order = append(a.order, f)
}

func (a *aggregator) result() []Finding {
	out := make([]Finding, len(a.order))
	for i, f := range a.order {
		out[i] = *f
	}
	return out
}

// chunk bounds for scanning one very long text: it is read in windows of
// chunkSize bytes that overlap by chunkOverlap, and a window reports the
// matches that start in its own part. A match longer than chunkOverlap is
// never complete in the following window, so rules keep their spans below it.
const (
	chunkSize    = 1 << 20
	chunkOverlap = 32 << 10
)

// findLong is findIn for texts of any length.
func findLong(s string, on map[string]bool) []Match {
	ms, _ := findLongCtx(context.Background(), s, on)
	return ms
}

// findLongCtx is findLong that checks ctx before each chunk and returns
// ErrCancelled once it is done.
func findLongCtx(ctx context.Context, s string, on map[string]bool) ([]Match, error) {
	if len(s) <= chunkSize {
		return findIn(s, on), nil
	}
	var out []Match
	step := chunkSize - chunkOverlap
	for from := 0; from < len(s); from += step {
		if err := cancelled(ctx); err != nil {
			return nil, err
		}
		end := min(len(s), from+chunkSize)
		last := end == len(s)
		for _, m := range findIn(s[from:end], on) {
			if !last && m.Start >= step {
				continue
			}
			m.Start, m.End = m.Start+from, m.End+from
			out = append(out, m)
		}
		if last {
			break
		}
	}
	return out, nil
}

// isBase64Blob reports whether s is a long run of base64 alphabet characters.
func isBase64Blob(s string) bool {
	if len(s) < 8192 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '=' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// skipString reports whether a string value is encoded data that no rule can
// match: a long base64 run under "signature" or "data". Any other string under
// those keys is scanned.
func skipString(key, s string) bool {
	return (key == "signature" || key == "data") && isBase64Blob(s)
}

// lineKeywords is the union of rule keywords, used to skip jsonl lines that
// cannot hold a secret before decoding them.
var lineKeywords = func() [][]byte {
	var out [][]byte
	for _, r := range Rules {
		for _, k := range r.Keywords {
			out = append(out, []byte(k))
		}
	}
	return out
}()

// lineMayMatch reports whether a raw line can hold a secret, comparing ASCII
// letters folded; a line with an ASCII \u00xx escape or an escaped slash
// always can, because the escape may spell a keyword such as "://".
func lineMayMatch(raw []byte) bool { return engine().ix.mayMatch(raw) || shortKeyword(raw) }

// lineMayMatchRef is the reference for lineMayMatch, on a lowercased line.
func lineMayMatchRef(lower []byte) bool {
	if bytes.Contains(lower, []byte(`\u00`)) || bytes.Contains(lower, []byte(`\/`)) {
		return true
	}
	for _, k := range lineKeywords {
		if bytes.Contains(lower, k) {
			return true
		}
	}
	return false
}

// shortKeyword covers keywords too short for the index (one byte).
func shortKeyword(raw []byte) bool {
	for _, k := range lineKeywords {
		if len(k) < 2 && bytes.Contains(bytes.ToLower(raw), k) {
			return true
		}
	}
	return false
}

// jsonText turns one valid JSON line into the text the rules run on: every
// string, object keys and shadowed duplicate keys included, with its escapes
// decoded and in document order, joined by the line's structure so a key and
// its value stay adjacent. Encoded data (see skipString) is left out. uuid is
// the top-level "uuid" value. ok is false when b is not one JSON value.
func jsonText(b []byte) (text, uuid string, ok bool) {
	if !json.Valid(b) {
		return "", "", false
	}
	type frame struct {
		obj, expectKey bool
		key            string
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var out strings.Builder
	out.Grow(len(b))
	var st []frame
	done := func() {
		if n := len(st); n > 0 && st[n-1].obj {
			st[n-1].expectKey = true
		}
		out.WriteByte(',')
	}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return out.String(), uuid, true
		}
		if err != nil {
			return "", "", false
		}
		n := len(st)
		switch t := tok.(type) {
		case json.Delim:
			if t == '{' || t == '[' {
				key := ""
				if n > 0 {
					key = st[n-1].key
				}
				st = append(st, frame{obj: t == '{', expectKey: t == '{', key: key})
				out.WriteRune(rune(t))
			} else {
				st = st[:n-1]
				out.WriteRune(rune(t))
				done()
			}
		case string:
			if n > 0 && st[n-1].obj && st[n-1].expectKey {
				st[n-1].key, st[n-1].expectKey = t, false
				out.WriteByte('"')
				out.WriteString(t)
				out.WriteString(`":`)
				continue
			}
			key := ""
			if n > 0 {
				key = st[n-1].key
			}
			if n == 1 && st[0].obj && key == "uuid" {
				uuid = t
			}
			if skipString(key, t) {
				t = ""
			}
			out.WriteByte('"')
			out.WriteString(t)
			out.WriteByte('"')
			done()
		case json.Number:
			out.WriteString(string(t))
			done()
		case bool:
			out.WriteString(strconv.FormatBool(t))
			done()
		default:
			out.WriteString("null")
			done()
		}
	}
}

// unescape decodes the JSON string escapes of a raw line in place of a JSON
// parse, for a line that is not valid JSON; invalid escapes stay as written.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' || i+1 >= len(s) {
			b.WriteByte(c)
			continue
		}
		i++
		switch s[i] {
		case '"', '\\', '/':
			b.WriteByte(s[i])
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'u':
			r, n := hex4(s[i+1:])
			if n == 0 {
				b.WriteString(`\u`)
				continue
			}
			i += n
			if utf16.IsSurrogate(r) && strings.HasPrefix(s[i+1:], `\u`) {
				if r2, n2 := hex4(s[i+3:]); n2 > 0 {
					if d := utf16.DecodeRune(r, r2); d != utf8.RuneError {
						r = d
						i += 2 + n2
					}
				}
			}
			b.WriteRune(r)
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// hex4 parses four hex digits at the start of s.
func hex4(s string) (rune, int) {
	if len(s) < 4 {
		return 0, 0
	}
	v, err := strconv.ParseUint(s[:4], 16, 32)
	if err != nil {
		return 0, 0
	}
	return rune(v), 4 //nolint:gosec // v holds four hex digits, at most 0xFFFF
}

// lineMatches finds the matches of one jsonl line and the text they refer
// to: the structure-joined strings of a valid JSON line, else the raw line
// followed by its escape-decoded form (matches found in both count once).
func lineMatches(b []byte, on map[string]bool) (text, uuid string, ms []Match) {
	text, uuid, ok := jsonText(b)
	if ok {
		return text, uuid, findLong(text, on)
	}
	raw := string(b)
	ms = findLong(raw, on)
	dec := unescape(raw)
	if dec == raw {
		return raw, "", ms
	}
	// The decoded text is appended after a separator so spans index one string.
	text = raw + "\n" + dec
	seen := map[string]bool{}
	for _, m := range ms {
		seen[m.Rule+"|"+m.Hash] = true
	}
	off := len(raw) + 1
	for _, m := range findLong(dec, on) {
		if !seen[m.Rule+"|"+m.Hash] {
			m.Start, m.End = m.Start+off, m.End+off
			ms = append(ms, m)
		}
	}
	return text, "", ms
}

// ScanJSONL scans every record of a jsonl file: all strings, keys and
// duplicate keys included, with JSON escapes decoded. A line that is not valid
// JSON is scanned raw and with its escapes decoded.
func ScanJSONL(path string) ([]Finding, error) { return scanJSONL(path, nil) }

// ScanJSONLCounted is ScanJSONL that also returns the number of lines left
// unscanned because they exceed maxLine.
func ScanJSONLCounted(path string) ([]Finding, int, error) { return scanJSONLCounted(path, nil) }

func scanJSONL(path string, on map[string]bool) ([]Finding, error) {
	fs, _, err := scanJSONLCounted(path, on)
	return fs, err
}

func scanJSONLCounted(path string, on map[string]bool) ([]Finding, int, error) {
	f, err := safeio.OpenRegular(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	agg := newAggregator()
	skipped := 0
	br := bufio.NewReaderSize(f, 256<<10)
	// Matches only keep strings derived from the line (hash, mask, uuid), so
	// the line buffer is reused for the next one.
	var buf []byte
	for line := 1; ; line++ {
		b, tooLong, err := readLineInto(buf, br, maxLine)
		if !tooLong {
			buf = b
		}
		switch {
		case tooLong:
			skipped++
		case len(b) > 0 && lineMayMatch(b):
			_, uuid, ms := lineMatches(b, on)
			for _, m := range ms {
				agg.add(m, line, uuid)
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return agg.result(), skipped, err
		}
	}
	return agg.result(), skipped, nil
}

// maxLine bounds the size of one jsonl line that is scanned or redacted; a
// longer line is skipped by the scan and refused by the redaction.
const maxLine = 32 << 20

// readLine returns the next line of br with its newline. A line longer than
// limit is consumed to its end and reported as tooLong with no content.
func readLine(br *bufio.Reader, limit int) (line []byte, tooLong bool, err error) {
	return readLineInto(nil, br, limit)
}

// readLineInto is readLine appending to buf[:0], so a caller that is done
// with a line before reading the next one can reuse its memory.
func readLineInto(buf []byte, br *bufio.Reader, limit int) (line []byte, tooLong bool, err error) {
	line = buf[:0]
	for {
		chunk, e := br.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(chunk) > limit {
				line, tooLong = nil, true
			} else {
				line = append(line, chunk...)
			}
		}
		if !errors.Is(e, bufio.ErrBufferFull) {
			return line, tooLong, e
		}
	}
}

// maxTextFile bounds the size of a plain file that ScanText reads.
const maxTextFile = 128 << 20

// ErrTooLarge is returned by ScanText for a file over the size limit, which
// is not scanned; a binary file is skipped without an error.
var ErrTooLarge = errors.New("file too large to scan")

// ScanText scans a plain text file, UTF-16 included. Binary files are
// skipped and oversized ones fail with ErrTooLarge.
func ScanText(path string) ([]Finding, error) { return scanText(path, nil) }

// textEnc is the encoding of a text file.
type textEnc struct {
	utf16     bool
	bigEndian bool
	bom       bool
}

// detectUTF16 recognizes UTF-16 by its byte order mark or, without one, by
// ASCII-range text showing NUL bytes at every second position.
func detectUTF16(b []byte) (textEnc, bool) {
	if len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe && !(len(b) >= 4 && b[2] == 0 && b[3] == 0) {
		return textEnc{utf16: true, bom: true}, true
	}
	if len(b) >= 2 && b[0] == 0xfe && b[1] == 0xff {
		return textEnc{utf16: true, bigEndian: true, bom: true}, true
	}
	head := b[:min(len(b), 1024)]
	pairs := len(head) / 2
	if pairs < 2 {
		return textEnc{}, false
	}
	even, odd := 0, 0
	for i := 0; i+1 < len(head); i += 2 {
		if head[i] == 0 {
			even++
		}
		if head[i+1] == 0 {
			odd++
		}
	}
	switch {
	case odd*2 >= pairs && even == 0:
		return textEnc{utf16: true}, true
	case even*2 >= pairs && odd == 0:
		return textEnc{utf16: true, bigEndian: true}, true
	}
	return textEnc{}, false
}

func decodeUTF16(b []byte, e textEnc) string {
	if e.bom {
		b = b[2:]
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		if e.bigEndian {
			u[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
		} else {
			u[i] = uint16(b[2*i+1])<<8 | uint16(b[2*i])
		}
	}
	return string(utf16.Decode(u))
}

func encodeUTF16(s string, e textEnc) []byte {
	u := utf16.Encode([]rune(s))
	out := make([]byte, 0, 2*len(u)+2)
	put := func(v uint16) {
		if e.bigEndian {
			out = append(out, byte(v>>8), byte(v)) //nolint:gosec // splitting a UTF-16 unit into its two bytes
		} else {
			out = append(out, byte(v), byte(v>>8)) //nolint:gosec // splitting a UTF-16 unit into its two bytes
		}
	}
	if e.bom {
		put(0xfeff)
	}
	for _, v := range u {
		put(v)
	}
	return out
}

// textFile is a text file read for scanning or redaction.
type textFile struct {
	text []byte  // UTF-8 content; nil for a binary or oversized file
	enc  textEnc // encoding of the file on disk
	raw  []byte  // the bytes as stored
	// tooLarge is set for an oversized file; readers that only skip such a
	// file ignore it.
	tooLarge bool
}

// readText reads a text file; text is nil for a binary or oversized one.
// UTF-16 content is decoded.
func readText(path string) (textFile, error) {
	f, err := safeio.OpenRegular(path)
	if err != nil {
		return textFile{}, err
	}
	defer f.Close()
	return readTextFrom(f)
}

// readTextFrom is readText for an opened file, read from its start.
func readTextFrom(f *os.File) (textFile, error) {
	st, err := f.Stat()
	if err != nil {
		return textFile{}, err
	}
	if st.Size() > maxTextFile {
		return textFile{tooLarge: true}, nil
	}
	b, err := io.ReadAll(io.LimitReader(f, maxTextFile+1))
	if err != nil {
		return textFile{}, err
	}
	if len(b) > maxTextFile {
		return textFile{tooLarge: true}, nil
	}
	if enc, ok := detectUTF16(b); ok {
		return textFile{text: []byte(decodeUTF16(b, enc)), enc: enc, raw: b}, nil
	}
	if bytes.IndexByte(b[:min(len(b), 1024)], 0) >= 0 {
		return textFile{}, nil
	}
	return textFile{text: b, raw: b}, nil
}

func scanText(path string, on map[string]bool) ([]Finding, error) {
	tf, err := readText(path)
	if err != nil {
		return nil, err
	}
	if tf.tooLarge {
		return nil, ErrTooLarge
	}
	if tf.text == nil {
		return nil, nil
	}
	text := string(tf.text)
	agg := newAggregator()
	line, pos := 1, 0
	for _, m := range findLong(text, on) {
		line += strings.Count(text[pos:m.Start], "\n")
		pos = m.Start
		agg.add(m, line, "")
	}
	return agg.result(), nil
}
