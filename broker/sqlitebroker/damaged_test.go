package sqlitebroker

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"syscall"
	"testing"
	"testing/iotest"
)

// A file is damaged for what was read of it, never for a read that failed.
func TestDamagedIsNotUnreadable(t *testing.T) {
	good := make([]byte, 100)
	copy(good, "SQLite format 3\x00")
	binary.BigEndian.PutUint32(good[68:], applicationID)
	other := bytes.Clone(good)
	other[68]++
	eio := iotest.ErrReader(syscall.EIO)
	for _, tt := range []struct {
		what          string
		err           error
		fine, damaged bool
	}{
		{"a project", header(bytes.NewReader(good)), true, false},
		{"empty", header(bytes.NewReader(nil)), false, true},
		{"cut short", header(bytes.NewReader(good[:71])), false, true},
		{"another program's", header(bytes.NewReader(other)), false, true},
		{"no database", header(bytes.NewReader(bytes.Repeat([]byte("x"), 100))), false, true},
		{"unreadable", header(eio), false, false},
		{"unreadable past its beginning", header(io.MultiReader(bytes.NewReader(good[:40]), eio)), false, false},
		{"it says", said(true, nil, "no"), true, false},
		{"it does not say", said(false, nil, "no"), false, true},
		{"whether it says is unreadable", said(false, syscall.EIO, "no"), false, false},
	} {
		err := asBroker(tt.err)
		if (err == nil) != tt.fine || Damaged(err) != tt.damaged || Damaged(fmt.Errorf("x: %w", err)) != tt.damaged {
			t.Errorf("%s: %v, damaged %v", tt.what, err, Damaged(err))
		}
		if !tt.fine && !tt.damaged && !errors.Is(tt.err, syscall.EIO) {
			t.Errorf("%s: %v", tt.what, tt.err)
		}
	}
}
