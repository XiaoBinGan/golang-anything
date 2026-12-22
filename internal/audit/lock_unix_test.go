//go:build unix

package audit

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestAnEntryWaitsForAWriterHoldingTheLog(t *testing.T) {
	dir := t.TempDir()
	entry := testGateEntry()
	if err := AppendEntry(dir, entry); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, File)
	held, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := lockFile(held); err != nil {
		t.Fatal(err)
	}
	if _, err := held.WriteString(`{"time":"","command":"gate",`); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		done <- AppendEntry(dir, entry)
	}()
	<-started
	select {
	case err := <-done:
		t.Fatalf("append returned while another writer held the log: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	if _, err := held.WriteString(`"change":"gate","version":"1.0.0"}` + "\n"); err != nil {
		t.Fatal(err)
	}
	unlockFile(held)
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("append did not resume after the log lock was released")
	}

	log, err := ReadLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if log.Unreadable != 0 {
		t.Fatalf("unreadable = %d", log.Unreadable)
	}
	if !reflect.DeepEqual(log.Entries, []Entry{entry, entry, entry}) {
		t.Fatalf("entries = %#v", log.Entries)
	}
}
