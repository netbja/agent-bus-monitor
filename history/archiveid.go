package history

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

// archiveIDField is the archive's id in cursor.json, beside the streams'
// positions (no stream bears that name).
const archiveIDField = "archive_id"

// archiveIDForm is an archive id: 16 random bytes in hex.
var archiveIDForm = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ValidArchiveID says whether id has an archive id's form.
func ValidArchiveID(id string) bool { return archiveIDForm.MatchString(id) }

// ArchiveID reads the id of the archive in dir (archive-isolation): "" with
// no error when there is no archive or its cursor predates ids (a reader
// then reads it beside no broker); an error when the cursor or its id
// cannot be read, never a guess.
func ArchiveID(dir string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dir, cursorFile))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var c map[string]string
	if err := json.Unmarshal(b, &c); err != nil {
		return "", fmt.Errorf("%s: %w", cursorFile, err)
	}
	id, ok := c[archiveIDField]
	if !ok {
		return "", nil
	}
	if !archiveIDForm.MatchString(id) {
		return "", fmt.Errorf("%s: a malformed archive id", cursorFile)
	}
	return id, nil
}

// BelongsTo says whether the archive in dir is the one the broker names
// (brokerID reads {p}:archive-id there): the archive follows the project's
// name only, so beside another broker of that name (a --test-broker) it is
// someone else's. Every failure to tell is a no, with why: an archive
// without an id, an unreadable id, a broker that cannot say or names none.
// history and economy read the archive only on a yes (archive-isolation).
func BelongsTo(ctx context.Context, dir string, brokerID func(context.Context) (string, error)) (bool, string) {
	own, err := ArchiveID(dir)
	if err != nil {
		return false, fmt.Sprintf("its id cannot be read (%v)", err)
	}
	if own == "" {
		return false, "it names no broker yet (the dispatcher names it on its next pass)"
	}
	if brokerID == nil {
		return false, "the broker cannot say it is this archive's"
	}
	theirs, err := brokerID(ctx)
	switch {
	case err != nil:
		return false, fmt.Sprintf("the broker cannot say it is this archive's (%v)", err)
	case theirs == "":
		return false, "this broker names no archive"
	case theirs != own:
		return false, "it is another broker's"
	}
	return true, ""
}
