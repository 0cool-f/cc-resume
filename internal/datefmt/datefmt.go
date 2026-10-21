// Package datefmt formats the dates shown to the user, day before month.
package datefmt

import "time"

// Full formats t in local time as DD/MM/YYYY HH:MM.
func Full(t time.Time) string { return t.Local().Format("02/01/2006 15:04") }

// Short formats t in local time as DD/MM HH:MM within the year of now and as
// DD/MM/YYYY otherwise; the result is 11 cells wide.
func Short(t, now time.Time) string {
	t = t.Local()
	if t.Year() == now.Local().Year() {
		return t.Format("02/01 15:04")
	}
	return t.Format("02/01/2006 ")
}

// Month converts a YYYY-MM key into MM/YYYY; other keys are returned as is.
func Month(key string) string {
	if t, err := time.Parse("2006-01", key); err == nil {
		return t.Format("01/2006")
	}
	return key
}
