package main

import (
	"os"
	"time"
)

func lastActive(last, now time.Time) string { return "" }

func homeTilde(dir, home string) string { return dir }

func projectsScreen(f *os.File, getenv func(string) string) (width int, color bool) { return 0, false }
