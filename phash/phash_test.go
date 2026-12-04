package phash

import (
	"image"
	"image/color"
	"math/rand"
	"testing"
)

// synthetic "card art": deterministic blocky pattern from a seed, rendered at any size
func card(seed int64, size int) *image.RGBA {
	r := rand.New(rand.NewSource(seed))
	var cells [12][12]uint8
	for y := range cells {
		for x := range cells[y] {
			cells[y][x] = uint8(r.Intn(256))
		}
	}
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			v := cells[y*12/size][x*12/size]
			img.Set(x, y, color.RGBA{v, v, v, 255})
		}
	}
	return img
}

func perturb(src *image.RGBA, seed int64, noise int, bright int) *image.RGBA {
	r := rand.New(rand.NewSource(seed))
	out := image.NewRGBA(src.Bounds())
	for y := 0; y < src.Bounds().Dy(); y++ {
		for x := 0; x < src.Bounds().Dx(); x++ {
			c := src.RGBAAt(x, y)
			d := bright + r.Intn(2*noise+1) - noise
			cl := func(v int) uint8 { if v < 0 { return 0 }; if v > 255 { return 255 }; return uint8(v) }
			out.SetRGBA(x, y, color.RGBA{cl(int(c.R) + d), cl(int(c.G) + d), cl(int(c.B) + d), 255})
		}
	}
	return out
}

func TestIdentifiesCardsAfterRescaleBrightnessAndNoise(t *testing.T) {
	var refs []Ref
	for i := int64(0); i < 200; i++ {
		refs = append(refs, Ref{ID: string(rune('A'+i%26)) + string(rune('0'+i/26)), Hash: DHash(card(i, 240))})
	}
	correct := 0
	for i := int64(0); i < 200; i++ {
		photo := perturb(card(i, 180), i+1000, 12, 15) // different resolution, brighter, noisy
		m, ok := Identify(refs, DHash(photo), 12, 4)
		if ok && m.ID == refs[i].ID {
			correct++
		}
	}
	if correct < 190 {
		t.Fatalf("identified %d/200", correct)
	}
	t.Logf("identified %d/200 synthetic cards after rescale+brightness+noise", correct)
}

func TestRejectsUnknownAndAmbiguous(t *testing.T) {
	refs := []Ref{{"a", DHash(card(1, 240))}, {"b", DHash(card(2, 240))}}
	if _, ok := Identify(refs, DHash(card(999, 240)), 10, 4); ok {
		t.Fatal("unknown card should not match within tight distance")
	}
	h := DHash(card(1, 240))
	twin := []Ref{{"x", h}, {"y", h ^ 1}} // two near-identical references -> margin 1 -> ambiguous
	if _, ok := Identify(twin, h, 10, 4); ok {
		t.Fatal("ambiguous match must be rejected")
	}
	if _, ok := Identify(nil, h, 10, 4); ok {
		t.Fatal("empty catalog")
	}
}

func TestDistanceIsHammingAndDHashIsStable(t *testing.T) {
	if Distance(0b1011, 0b0001) != 2 {
		t.Fatal("hamming")
	}
	if DHash(card(7, 100)) != DHash(card(7, 100)) {
		t.Fatal("deterministic")
	}
}
