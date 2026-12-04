// Package phash identifies card images with a 64-bit difference hash (dHash): robust to rescaling, brightness and mild noise.
package phash

import (
	"image"
	"math/bits"
)

// DHash downsamples to 9x8 by box averaging, then sets bit i when a pixel is brighter than its right neighbour.
func DHash(img image.Image) uint64 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	var grid [8][9]float64
	for gy := 0; gy < 8; gy++ {
		for gx := 0; gx < 9; gx++ {
			x0, x1 := b.Min.X+gx*w/9, b.Min.X+(gx+1)*w/9
			y0, y1 := b.Min.Y+gy*h/8, b.Min.Y+(gy+1)*h/8
			if x1 <= x0 {
				x1 = x0 + 1
			}
			if y1 <= y0 {
				y1 = y0 + 1
			}
			var sum float64
			n := 0
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					r, g, bl, _ := img.At(x, y).RGBA()
					sum += 0.299*float64(r) + 0.587*float64(g) + 0.114*float64(bl)
					n++
				}
			}
			grid[gy][gx] = sum / float64(n)
		}
	}
	var hash uint64
	for gy := 0; gy < 8; gy++ {
		for gx := 0; gx < 8; gx++ {
			if grid[gy][gx] > grid[gy][gx+1] {
				hash |= 1 << uint(gy*8+gx)
			}
		}
	}
	return hash
}

func Distance(a, b uint64) int { return bits.OnesCount64(a ^ b) }

type Ref struct {
	ID   string
	Hash uint64
}

type Match struct {
	ID       string
	Distance int
	Margin   int // distance gap to the runner-up: small margin = ambiguous
}

// Identify returns the nearest reference if it is within maxDist and clearly better than the runner-up (by minMargin).
func Identify(refs []Ref, h uint64, maxDist, minMargin int) (Match, bool) {
	best, second := 65, 65
	bestID := ""
	for _, r := range refs {
		d := Distance(r.Hash, h)
		if d < best {
			second, best, bestID = best, d, r.ID
		} else if d < second {
			second = d
		}
	}
	if bestID == "" || best > maxDist {
		return Match{}, false
	}
	m := Match{ID: bestID, Distance: best, Margin: second - best}
	return m, len(refs) == 1 || m.Margin >= minMargin
}
