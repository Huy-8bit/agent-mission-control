package knowledge

import (
	"archive/zip"
	"compress/flate"
	gocontext "context"
	"io"
	"runtime"
	"sync"
)

// newZip never packs a file so much that openZip would take it for harm.
func newZip(w io.Writer) *zip.Writer {
	z := zip.NewWriter(w)
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return newGentle(w), nil })
	return z
}

const (
	gentleRatio = maxRatio / 2
	gentlePiece = 64 << 10
)

// gentle packs like flate, but writes a piece as it is when everything so far shrank to less
// than a hundredth. Both kinds of pieces make one valid stream.
type gentle struct {
	to         *tally
	pack, copy *flate.Writer
	now        *flate.Writer // the one that was used last
	in         int64
}

type tally struct {
	w io.Writer
	n int64
}

func (t *tally) Write(p []byte) (int, error) {
	n, err := t.w.Write(p)
	t.n += int64(n)
	return n, err
}

func newGentle(w io.Writer) *gentle {
	g := &gentle{to: &tally{w: w}}
	g.pack, _ = flate.NewWriter(g.to, flate.BestSpeed)
	g.now = g.pack
	return g
}

func (g *gentle) Write(p []byte) (done int, err error) {
	for len(p) > 0 {
		n := min(len(p), gentlePiece)
		want := g.pack
		if g.in+int64(n) > ratioFrom/2 && (g.in+int64(n))/gentleRatio > g.to.n {
			if g.copy == nil {
				if g.copy, err = flate.NewWriter(g.to, flate.NoCompression); err != nil {
					return done, err
				}
			}
			want = g.copy
		}
		if want != g.now {
			if err := g.now.Flush(); err != nil {
				return done, err
			}
			want.Reset(g.to) // it must not point back into what the other one wrote
			g.now = want
		}
		if _, err := g.now.Write(p[:n]); err != nil {
			return done, err
		}
		g.in, done, p = g.in+int64(n), done+n, p[n:]
	}
	return done, nil
}

func (g *gentle) Close() error { return g.now.Close() }

const largeFile = 2 << 20

// Each calls do for the numbers below n, several at a time. Large files go one after the
// other, because the search in one of them uses all processors and memory for itself. It
// returns the first error and calls do no more after it.
func Each(ctx gocontext.Context, n int, size func(i int) int64, do func(ctx gocontext.Context, i int) error) error {
	ctx, stop := gocontext.WithCancelCause(ctx)
	defer stop(nil)
	var work sync.WaitGroup
	var large sync.Mutex
	next := make(chan int)
	for range min(n, 4, runtime.GOMAXPROCS(0)) {
		work.Go(func() {
			for i := range next {
				err := func() error {
					if size(i) > largeFile {
						large.Lock()
						defer large.Unlock()
					}
					if ctx.Err() != nil {
						return ctx.Err()
					}
					return do(ctx, i)
				}()
				if err != nil {
					stop(err)
				}
			}
		})
	}
	for i := 0; i < n && ctx.Err() == nil; i++ {
		select {
		case next <- i:
		case <-ctx.Done():
		}
	}
	close(next)
	work.Wait()
	return gocontext.Cause(ctx)
}
