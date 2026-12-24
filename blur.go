package main

import (
	"context"
	"image"
	"sort"
	"sync"
	"sync/atomic"
)

const (
	blurLong  = 1200 // pictures are judged at about the size they fill on a screen
	blurSeg   = 16   // length of the strips looked at
	blurMinHi = 640  // smaller pictures are icons and web graphics, not photos
)

// Below these scores a photo counts as very blurry, blurry or soft. They were
// set on 240 real photos and 480 artificially blurred copies.
var blurLevels = [3]float64{0.20, 0.26, 0.30}

func blurLevel(score float64) int {
	for i, t := range blurLevels {
		if score < t {
			return i + 1
		}
	}
	return 0
}

// sharpness scores how crisp the crispest parts of a picture are, 0 to 1.
//
// It cuts the picture into short strips. Where a strip crosses a real edge
// (enough contrast), it asks how much of that contrast happens within one pixel:
// a lot for a crisp edge, only a sliver for a smeared one. Taking a high percentile
// means a portrait with a soft background still counts as sharp. Doing it separately
// along rows and columns catches camera shake, which smears edges in one direction.
func sharpness(p planes) (score float64, ok bool) {
	q := denoise(p)
	if score, ok = edgeScore(q, 50); !ok {
		score, ok = edgeScore(q, 25) // dim or hazy picture
	}
	return
}

// denoise applies a small 1-2-1 blur so grain is not mistaken for detail.
func denoise(p planes) planes {
	a, w, h := p.p[0], p.w, p.h
	t, o := make([]float32, len(a)), make([]float32, len(a))
	for y := 0; y < h; y++ {
		r := a[y*w : (y+1)*w]
		for x := range r {
			t[y*w+x] = (r[max(0, x-1)] + 2*r[x] + r[min(w-1, x+1)]) / 4
		}
	}
	for y := 0; y < h; y++ {
		up, dn := max(0, y-1)*w, min(h-1, y+1)*w
		for x := 0; x < w; x++ {
			o[y*w+x] = (t[up+x] + 2*t[y*w+x] + t[dn+x]) / 4
		}
	}
	return planes{w, h, [][]float32{o}}
}

func edgeScore(p planes, contrast float32) (float64, bool) {
	const sharpest = 0.08 // judge by the crispest 8% of edges
	px := p.p[0]
	var hist [2][512]int
	var n [2]int
	measure := func(dir, start, step int) {
		lo, hi, prev := px[start], px[start], px[start]
		var g float32
		for k, i := 1, start+step; k < blurSeg; k, i = k+1, i+step {
			v := px[i]
			g = max(g, v-prev, prev-v)
			lo, hi = min(lo, v), max(hi, v)
			prev = v
		}
		if r := hi - lo; r >= contrast {
			hist[dir][min(511, int(g/r*512))]++
			n[dir]++
		}
	}
	for y := 0; y < p.h; y += 2 {
		for x := 0; x+blurSeg <= p.w; x += blurSeg / 2 {
			measure(0, y*p.w+x, 1)
		}
	}
	for y := 0; y+blurSeg <= p.h; y += blurSeg / 2 {
		for x := 0; x < p.w; x += 2 {
			measure(1, y*p.w+x, p.w)
		}
	}
	at := func(dir int) float64 {
		left := int(float64(n[dir]) * sharpest)
		for b := 511; b >= 0; b-- {
			if left -= hist[dir][b]; left < 0 {
				return float64(b) / 512
			}
		}
		return 0
	}
	// Too few edges (fog, a blank wall) and there is nothing to judge.
	need := p.w*p.h/6400 + 20
	switch {
	case n[0]+n[1] < need:
		return 0, false
	case n[0] < need/2:
		return at(1), true
	case n[1] < need/2:
		return at(0), true
	}
	return min(at(0), at(1)), true
}

type blurHit struct {
	id    int32
	score float32
}

// findBlurry scores every photo and returns the ones that might be blurry,
// blurriest first.
func findBlurry(ctx context.Context, s *store, workers int, pr *progress, keep func(id int32, thumb func() []byte)) []blurHit {
	pr.state.Store(stRunning)
	var ids []int32
	s.mu.RLock()
	for i := int32(1); i < int32(len(s.nodes)); i++ {
		n := &s.nodes[i]
		if n.kind != kindPhoto || n.flags&(fDir|fCloud|fNoAnalyze|fGone) != 0 || n.lock != lockNone || n.size < 20<<10 {
			continue
		}
		if e := extOf(n.name); canView(n.name) && e != "gif" {
			ids = append(ids, i)
		}
	}
	s.mu.RUnlock()
	pr.total.Store(int64(len(ids)))
	var (
		mu   sync.Mutex
		hits []blurHit
		next atomic.Int64
		wg   sync.WaitGroup
	)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				i := int(next.Add(1) - 1)
				if i >= len(ids) {
					return
				}
				img, orient, err := loadImage(s.path(ids[i]), blurMinHi)
				if err == nil {
					if sc, ok := sharpness(shrink(img, blurLong, true)); ok && blurLevel(sc) > 0 {
						mu.Lock()
						hits = append(hits, blurHit{ids[i], float32(sc)})
						mu.Unlock()
						keep(ids[i], func() []byte { return thumbOf(img, orient) })
					}
				}
				pr.done.Add(1)
			}
		}()
	}
	wg.Wait()
	sort.Slice(hits, func(a, b int) bool {
		if hits[a].score != hits[b].score {
			return hits[a].score < hits[b].score
		}
		return hits[a].id < hits[b].id
	})
	return hits
}

func thumbOf(img image.Image, orient int) []byte {
	b, err := renderJPEG(img, orient, 420, 80)
	if err != nil {
		return nil
	}
	return b
}
