package process

import (
	"bytes"
	"io"
	"os"
	"testing"
	"time"
)

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	until := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(until) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func patternBytes(n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = byte('a' + i%26)
	}
	return out
}

func TestDrainFinishKeepsOnlyTail(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int
		keep int
	}{
		{"last MiB of more", 3*Keep + 17, Keep},
		{"small cap", 1000, 64},
		{"cap above size", 100, Keep},
		{"exact cap", 512, 512},
		{"zero keeps nothing", 100, 0},
		{"negative keeps nothing", 100, -10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := patternBytes(tc.size)
			d := StartDrain(bytes.NewReader(data), tc.keep)
			got := d.Finish()
			want := data
			if tc.keep >= 0 && tc.keep < len(data) {
				want = data[len(data)-tc.keep:]
			} else if tc.keep < 0 {
				want = nil
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("Finish kept %d bytes, want %d", len(got), len(want))
			}
			if !d.IsFinished() {
				t.Fatal("drain is not finished after Finish")
			}
			if again := d.Finish(); len(again) != 0 {
				t.Fatalf("second Finish returned %d bytes", len(again))
			}
		})
	}
}

func TestDrainTrimBoundsStreamingBuffer(t *testing.T) {
	const keep = 64
	part1 := patternBytes(keep * 4)
	part2 := patternBytes(keep * 3)
	part2[0] = '!'
	pr, pw := io.Pipe()
	d := StartDrain(pr, keep)
	release := make(chan struct{})
	go func() {
		_, _ = pw.Write(part1)
		<-release
		_, _ = pw.Write(part2)
		_ = pw.Close()
	}()

	// The first write has been consumed while the writer is held back. The
	// streaming trim must have kept the buffer near the cap, not all of part1.
	waitFor(t, "the streamed tail to be trimmed", func() bool {
		n := d.kept.length()
		return n > 0 && n <= keep*2
	})
	close(release)

	got := d.Finish()
	total := append(append([]byte{}, part1...), part2...)
	want := total[len(total)-keep:]
	if !bytes.Equal(got, want) {
		t.Fatalf("Finish kept %q, want %q", got, want)
	}
}

func TestDrainTakeReturnsBeforeStreamEnds(t *testing.T) {
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pw.Close()
	d := StartDrain(pr, Keep)
	if _, err := pw.Write([]byte("kept")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the pipe drain to read its first bytes", func() bool {
		return d.kept.length() == 4
	})
	if d.IsFinished() {
		t.Fatal("drain finished while the writer was still open")
	}

	start := time.Now()
	got := d.Take()
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Take waited %s for a blocked pipe", elapsed)
	}
	if string(got) != "kept" {
		t.Fatalf("Take = %q, want %q", got, "kept")
	}
	// The woken reader lets go of the stream without the writer closing it.
	waitFor(t, "the taken drain to finish", d.IsFinished)
	if again := d.Take(); len(again) != 0 {
		t.Fatalf("second Take returned %q", again)
	}
	d.Stop()
}

func TestDrainStopWakesBlockedPipe(t *testing.T) {
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pw.Close()
	d := StartDrain(pr, Keep)
	time.Sleep(20 * time.Millisecond) // let the goroutine block in Read
	if d.IsFinished() {
		t.Fatal("drain finished with a live writer and no data")
	}
	d.Stop()
	waitFor(t, "Stop to wake the blocked reader", d.IsFinished)
	d.Stop()
	if got := d.Finish(); len(got) != 0 {
		t.Fatalf("Finish after Stop returned %q", got)
	}
}

func TestDrainTakeDiscardsLaterBytes(t *testing.T) {
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pw.Close()
	d := StartDrain(pr, Keep)
	if _, err := pw.Write([]byte("first")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first write", func() bool { return d.kept.length() == 5 })
	if got := string(d.Take()); got != "first" {
		t.Fatalf("Take = %q, want %q", got, "first")
	}
	// The goroutine is woken and the buffer is closed; nothing written later
	// can be retained even if the reader had already fetched it.
	if d.kept.append([]byte("late")) {
		t.Fatal("append after Take was accepted")
	}
}

func TestDrainNilStreamAndStopNil(t *testing.T) {
	d := StartDrain(nil, Keep)
	if !d.IsFinished() {
		t.Fatal("nil stream drain is not finished")
	}
	if got := d.Finish(); len(got) != 0 {
		t.Fatalf("nil stream Finish returned %q", got)
	}
	var none *Drain
	none.Stop()
	if got := none.Take(); got != nil {
		t.Fatalf("nil Drain Take returned %q", got)
	}
	if got := none.Finish(); got != nil {
		t.Fatalf("nil Drain Finish returned %q", got)
	}
	if !none.IsFinished() {
		t.Fatal("nil Drain is not finished")
	}
}
