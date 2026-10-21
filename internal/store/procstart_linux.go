//go:build linux

package store

import (
	"bufio"
	"bytes"
	"os"
	"strconv"
	"strings"
	"time"
)

// procStartOf returns the starttime field of /proc/<pid>/stat, the value
// Claude Code records as procStart; ok is false when it cannot be read.
func procStartOf(pid int) (string, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return "", false
	}
	return statStartTime(string(b))
}

// selfPIDNamespace is the pid namespace of this process as "pid:[<inode>]",
// the form that ends a pidDomain, or "" when it cannot be read.
func selfPIDNamespace() string {
	ns, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		return ""
	}
	return ns
}

// clockTicks is USER_HZ, the unit of the starttime field; it is 100 on every
// Linux architecture Go supports.
const clockTicks = 100

// procCreated is the wall-clock start of process pid: boot time plus its
// starttime in clock ticks.
func procCreated(pid int) (time.Time, bool) {
	ticks, ok := procStartOf(pid)
	if !ok {
		return time.Time{}, false
	}
	n, err := strconv.ParseInt(ticks, 10, 64)
	boot, bok := bootTime()
	if err != nil || !bok {
		return time.Time{}, false
	}
	return boot.Add(time.Duration(n) * time.Second / clockTicks), true
}

// bootTime is the btime line of /proc/stat.
func bootTime() (time.Time, bool) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := bytes.CutPrefix(sc.Bytes(), []byte("btime ")); ok {
			n, err := strconv.ParseInt(string(bytes.TrimSpace(v)), 10, 64)
			return time.Unix(n, 0), err == nil
		}
	}
	return time.Time{}, false
}

// foreignNamespace reports whether a pidDomain ("<os>:<host>:pid:[<ns>]")
// names a pid namespace other than this process's; its pids mean nothing here.
func foreignNamespace(domain string) bool {
	self := selfPIDNamespace()
	i := strings.LastIndex(domain, ":pid:")
	return self != "" && i >= 0 && domain[i+1:] != self
}
