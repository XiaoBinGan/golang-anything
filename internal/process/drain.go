package process

import (
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/rustguide"
)

// Keep is the default number of tail bytes retained for each output stream:
// 1 MiB, the port of upstream's KEEP constant.
const Keep = 1 << 20

const drainChunk = 8192

// Drain reads a stream to its end on a goroutine of its own, keeping a bounded
// buffer of the last bytes. It is the port of upstream's Drain and
// drain_io::drain.
//
// A Drain owns its stream: when the stream ends, or the Drain is stopped or
// taken, the stream is closed if it is an io.Closer. Once the Drain is taken
// or stopped the goroutine keeps nothing more, and a blocked Read on a pipe or
// other pollable file is woken so the goroutine lets go of the stream without
// waiting for EOF.
type Drain struct {
	kept *tailBuffer
	stop atomic.Bool
	done chan struct{}

	once    sync.Once
	closer  io.Closer
	release func()
	sink    io.Writer
}

// StartDrain starts reading stream and keeps at most the last keep bytes.
// A keep below zero keeps nothing. A nil stream finishes immediately. The
// caller must eventually call Take, Stop or Finish; Go has no drop hook to
// wake the reader for it.
func StartDrain(stream io.Reader, keep int) *Drain {
	return startDrain(stream, keep, nil)
}

// startDrain is StartDrain with an optional sink receiving every chunk in
// stream order. A sink write error stops forwarding but does not stop the
// tail: the command's pipe still has to be drained so it cannot block. The
// caller supplies any synchronization needed when two streams share a sink.
func startDrain(stream io.Reader, keep int, sink io.Writer) *Drain {
	if keep < 0 {
		keep = 0
	}
	return startDrainBuffered(stream, newTailBuffer(keep), sink)
}

// startCargoStderrDrain reads Cargo's stderr with upstream's CargoStderr
// retention: the last Keep bytes, but reserving room for the first recognized
// rustc diagnostic header that would otherwise be cut off.
func startCargoStderrDrain(stream io.Reader, sink io.Writer) *Drain {
	return startDrainBuffered(stream, newCargoStderrBuffer(), sink)
}

func startDrainBuffered(stream io.Reader, kept *tailBuffer, sink io.Writer) *Drain {
	d := &Drain{
		kept:    kept,
		done:    make(chan struct{}),
		release: func() {},
		sink:    sink,
	}
	if stream == nil {
		close(d.done)
		return d
	}
	if closer, ok := stream.(io.Closer); ok {
		d.closer = closer
	}
	if file, ok := stream.(*os.File); ok {
		// A pollable file turns a read deadline into a shutdown signal. This
		// matches upstream's unix drain, which makes the child stream
		// non-blocking and polls it together with a wake pipe.
		d.release = func() {
			_ = file.SetReadDeadline(time.Now())
			_ = file.Close()
		}
	} else {
		d.release = func() {
			if d.closer != nil {
				_ = d.closer.Close()
			}
		}
	}
	go func() {
		defer close(d.done)
		defer d.once.Do(d.release)
		d.read(stream)
	}()
	return d
}

// read is upstream's drain loop. A stop is checked before every read and every
// append, so a stream that never ends still stops at the next chunk.
func (d *Drain) read(stream io.Reader) {
	buf := make([]byte, drainChunk)
	sink := d.sink
	for {
		if d.stop.Load() {
			return
		}
		n, err := stream.Read(buf)
		if n > 0 {
			if d.stop.Load() || !d.kept.append(buf[:n]) {
				return
			}
			if sink != nil {
				if _, writeErr := sink.Write(buf[:n]); writeErr != nil {
					// Keep reading to preserve the bounded tail and avoid
					// blocking the child once the destination is gone.
					sink = nil
				}
			}
		}
		if err != nil {
			// EOF and every other read error end the drain, as upstream's
			// loop breaks on any error other than Interrupted. EINTR is
			// retried inside os.File.Read, and a woken stream reports a
			// deadline or closed-file error, which also ends here.
			return
		}
	}
}

// IsFinished reports whether the reading goroutine has ended.
func (d *Drain) IsFinished() bool {
	if d == nil {
		return true
	}
	select {
	case <-d.done:
		return true
	default:
		return false
	}
}

// Take stops the drain and returns what was read so far, trimmed to the
// retention cap. It does not wait for the stream to end, and the goroutine
// keeps nothing more afterwards. Later calls return nil. It is upstream's
// Drain::take, including the stop that Drop performs.
func (d *Drain) Take() []byte {
	if d == nil {
		return nil
	}
	d.stop.Store(true)
	kept := d.kept.take()
	d.once.Do(d.release)
	return kept
}

// Stop makes the drain keep nothing more and wakes its blocked reader, without
// waiting for the goroutine. It is what upstream's StopOnDrop does when a
// Drain is dropped; Go callers call it explicitly.
func (d *Drain) Stop() {
	if d == nil {
		return
	}
	d.stop.Store(true)
	d.kept.take()
	d.once.Do(d.release)
}

// Finish waits for the stream to end and returns everything kept, trimmed to
// the retention cap. It is upstream's Drain::finish.
func (d *Drain) Finish() []byte {
	if d == nil {
		return nil
	}
	<-d.done
	return d.kept.take()
}

// tailBuffer retains at most keep trailing bytes. It trims while streaming
// once the buffer grows past twice the cap, so a long-running writer costs at
// most about 2*cap plus one read chunk regardless of how much it prints. That
// is upstream's Retention::Tail policy and append threshold.
type tailBuffer struct {
	mu     sync.Mutex
	keep   int
	cargo  bool
	buf    []byte
	closed bool
}

func newTailBuffer(keep int) *tailBuffer {
	return &tailBuffer{keep: keep}
}

// newCargoStderrBuffer retains a Cargo stream under upstream's CargoStderr
// policy. Its cap is Keep, and trimming uses rustguide.TrimCargoStderr so one
// supported diagnostic header survives ahead of the tail.
func newCargoStderrBuffer() *tailBuffer {
	return &tailBuffer{keep: Keep, cargo: true}
}

// append adds p and reports whether the drain should keep reading. It returns
// false once the buffer was taken or stopped.
func (b *tailBuffer) append(p []byte) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return false
	}
	b.buf = append(b.buf, p...)
	// keep*2 can overflow for an absurd cap; a cap that large cannot be
	// reached in practice, and skipping the trim keeps the buffer bounded
	// only by the read itself.
	if b.keep <= int(^uint(0)>>1)/2 && len(b.buf) > b.keep*2 {
		b.trimLocked()
	}
	return true
}

func (b *tailBuffer) trimLocked() {
	if b.cargo {
		b.buf = rustguide.TrimCargoStderr(b.buf, b.keep)
		return
	}
	if len(b.buf) <= b.keep {
		return
	}
	if b.keep == 0 {
		b.buf = b.buf[:0]
		return
	}
	// Upstream's Retention::Tail starts at the byte offset len-cap, then
	// advances past continuation bytes (at most three) so a cut never leaves
	// a replacement character where a character that fits would have read.
	start := len(b.buf) - b.keep
	limit := len(b.buf)
	if start+3 < limit {
		limit = start + 3
	}
	for start < limit && b.buf[start]&0xC0 == 0x80 {
		start++
	}
	kept := len(b.buf) - start
	copy(b.buf, b.buf[start:])
	b.buf = b.buf[:kept]
}

// take closes the buffer to further appends and returns the retained tail.
func (b *tailBuffer) take() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	b.trimLocked()
	out := b.buf
	b.buf = nil
	return out
}

// length reports how many bytes are currently retained. Tests use it to wait
// for a blocked drain without consuming what it holds.
func (b *tailBuffer) length() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.buf)
}
