// Copyright (c) 2026 the go-pdfkit/pdfkit authors. All rights reserved.
// Use of this source code is governed by a BSD-3-Clause license that can be
// found in the LICENSE file at the root of this repository.

package pdfkit

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"testing"

	"github.com/go-pdfkit/reader"
)

// decodedImage is one image XObject read back through go-pdfkit/reader, which
// implements the predictors (ISO 32000-1 §7.4.4.4) independently of the writer.
type decodedImage struct {
	dict    reader.Dict
	samples []byte
	smask   *decodedImage
}

// readImages writes d and returns every image XObject that is not itself a soft
// mask, with its samples decoded and its soft mask attached.
func readImages(t *testing.T, d *Document) []decodedImage {
	t.Helper()
	var buf bytes.Buffer
	if err := d.Write(&buf); err != nil {
		t.Fatal(err)
	}
	doc, err := reader.Open(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	size, _ := doc.Trailer()["Size"].(reader.Integer)
	var load func(s *reader.Stream) decodedImage
	load = func(s *reader.Stream) decodedImage {
		data, _, err := doc.DecodeStream(s)
		if err != nil {
			t.Fatal(err)
		}
		di := decodedImage{dict: s.Dict, samples: data}
		if ref, ok := s.Dict["SMask"].(reader.Ref); ok {
			o, err := doc.Get(ref)
			if err != nil {
				t.Fatal(err)
			}
			m, _ := o.(*reader.Stream)
			sm := load(m)
			di.smask = &sm
		}
		return di
	}
	var out []decodedImage
	for n := 1; n < int(size); n++ {
		o, err := doc.Get(reader.Ref{Num: n})
		if err != nil {
			continue
		}
		s, ok := o.(*reader.Stream)
		if !ok || s.Dict["Subtype"] != reader.Name("Image") || s.Dict["ColorSpace"] == reader.Name("DeviceGray") {
			continue
		}
		out = append(out, load(s))
	}
	return out
}

// noisyRGBA is a smooth gradient with a little noise and, if alpha, a varying
// alpha channel: what a rendered page or a photograph looks like to a filter.
func noisyRGBA(w, h int, alpha bool, seed int64) *image.NRGBA {
	rng := rand.New(rand.NewSource(seed))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a := uint8(255)
			if alpha {
				a = uint8(x*255/max(w, 1)) | 1
			}
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(x + rng.Intn(3)), G: uint8(y + rng.Intn(3)), B: uint8(x/2 + y/2 + rng.Intn(3)), A: a,
			})
		}
	}
	return img
}

func TestPredictorRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name  string
		w, h  int
		alpha bool
	}{
		{"1x1", 1, 1, false},
		{"1x1 alpha", 1, 1, true},
		{"odd width", 7, 5, false},
		{"odd width alpha", 13, 3, true},
		{"one row", 33, 1, true},
		{"one column", 1, 40, true},
		{"larger", 211, 97, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img := noisyRGBA(tc.w, tc.h, tc.alpha, 1)
			d := New(Options{})
			d.AddPage(A4).DrawImage(img, Rect{X: 0, Y: 0, Width: 10, Height: 10})
			got := readImages(t, d)
			if len(got) != 1 {
				t.Fatalf("%d images, want 1", len(got))
			}
			rgb, alpha, hasAlpha := samples(img)
			if !bytes.Equal(got[0].samples, rgb) {
				t.Errorf("RGB samples differ after the predictor round trip")
			}
			// Tiny images may be smaller without the predictor; a real one is not.
			p, has := got[0].dict["DecodeParms"].(reader.Dict)
			if tc.w*tc.h >= 1000 && !has {
				t.Errorf("no DecodeParms on a %dx%d gradient", tc.w, tc.h)
			}
			if has && (p["Predictor"] != reader.Integer(15) || p["Colors"] != reader.Integer(3) ||
				p["BitsPerComponent"] != reader.Integer(8) || p["Columns"] != reader.Integer(tc.w)) {
				t.Errorf("DecodeParms = %v", p)
			}
			if !hasAlpha {
				if got[0].smask != nil {
					t.Errorf("opaque image has a soft mask")
				}
				return
			}
			if got[0].smask == nil || !bytes.Equal(got[0].smask.samples, alpha) {
				t.Fatalf("alpha samples differ after the predictor round trip")
			}
			sp, shas := got[0].smask.dict["DecodeParms"].(reader.Dict)
			if tc.w*tc.h >= 1000 && !shas {
				t.Errorf("no DecodeParms on the soft mask of a %dx%d gradient", tc.w, tc.h)
			}
			if shas && (sp["Colors"] != reader.Integer(1) || sp["Columns"] != reader.Integer(tc.w)) {
				t.Errorf("soft mask DecodeParms = %v", sp)
			}
		})
	}
}

func TestPredictorIsOffWhenAsked(t *testing.T) {
	img := noisyRGBA(16, 16, true, 2)
	d := New(Options{NoImagePredictor: true})
	d.AddPage(A4).DrawImage(img, Rect{Width: 10, Height: 10})
	got := readImages(t, d)
	if _, has := got[0].dict["DecodeParms"]; has {
		t.Errorf("DecodeParms written with NoImagePredictor")
	}
	rgb, alpha, _ := samples(img)
	if !bytes.Equal(got[0].samples, rgb) || !bytes.Equal(got[0].smask.samples, alpha) {
		t.Errorf("samples differ without predictor")
	}
}

// A flat two-colour graphic deflates better without filters; the writer must
// notice, and the plain stream must still round-trip.
func TestFlatGraphicKeepsPlainDeflate(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	rng := rand.New(rand.NewSource(6))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			c := color.RGBA{R: 255, G: 255, B: 255, A: 255}
			if rng.Intn(2) == 0 {
				c = color.RGBA{A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	d := New(Options{})
	d.AddPage(A4).DrawImage(img, Rect{Width: 10, Height: 10})
	got := readImages(t, d)
	if _, has := got[0].dict["DecodeParms"]; has {
		t.Errorf("predictor kept although plain deflate is smaller")
	}
	rgb, _, _ := samples(img)
	if !bytes.Equal(got[0].samples, rgb) {
		t.Errorf("samples differ")
	}
}

func TestZeroSizeImageHasNoPredictor(t *testing.T) {
	d := New(Options{})
	d.AddPage(A4).DrawImage(image.NewRGBA(image.Rect(0, 0, 0, 0)), Rect{Width: 1, Height: 1})
	var buf bytes.Buffer
	if err := d.Write(&buf); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(buf.Bytes(), []byte("/Predictor")) {
		t.Errorf("predictor declared for an empty image")
	}
}

// TestPredictorBeatsPlainDeflate is the ratio assertion: the stored stream must
// be close to what image/png makes of the same pixels (same filters, same
// deflate) and far below the unpredicted stream.
func TestPredictorBeatsPlainDeflate(t *testing.T) {
	img := noisyRGBA(400, 300, false, 3)
	var pb bytes.Buffer
	if err := png.Encode(&pb, img); err != nil {
		t.Fatal(err)
	}
	pngSize := pb.Len()
	stored := func(o Options) int {
		d := New(o)
		return int(d.AddImage(img).StoredLen())
	}
	with, without := stored(Options{}), stored(Options{NoImagePredictor: true})
	t.Logf("png=%d predictor=%d plain=%d", pngSize, with, without)
	if float64(with) > 1.15*float64(pngSize) {
		t.Errorf("predicted stream %d bytes vs image/png %d: more than 15%% above", with, pngSize)
	}
	if float64(with) > 0.6*float64(without) {
		t.Errorf("predicted stream %d bytes is not well below the plain %d", with, without)
	}
}

func TestPredictedImagesStillDedupe(t *testing.T) {
	d := New(Options{})
	img := noisyRGBA(20, 20, true, 4)
	d.AddPage(A4).DrawImage(img, Rect{Width: 5, Height: 5})
	d.AddPage(A4).DrawImage(noisyRGBA(20, 20, true, 4), Rect{Width: 5, Height: 5})
	if got := readImages(t, d); len(got) != 1 {
		t.Errorf("%d image objects for identical bitmaps, want 1", len(got))
	}
}

// The Paeth predictor of RFC 2083 section 6.6 breaks ties a, then b, then c.
func TestPaeth(t *testing.T) {
	for _, c := range []struct{ a, b, c, want byte }{
		{10, 20, 20, 10}, // a closest to p
		{0, 10, 0, 10},   // b closest to p
		{20, 30, 25, 25}, // c closest to p
		{5, 5, 5, 5},     // three-way tie keeps a
		{0, 10, 5, 5},    // p=5: pa=5, pb=5, pc=0, so c
	} {
		if got := paeth(c.a, c.b, c.c); got != c.want {
			t.Errorf("paeth(%d,%d,%d) = %d, want %d", c.a, c.b, c.c, got, c.want)
		}
	}
}

func TestPngPredictEdges(t *testing.T) {
	if pngPredict(nil, 3, 3) != nil || pngPredict([]byte{1}, 0, 1) != nil {
		t.Errorf("empty input must yield nil")
	}
	// Every filter must win somewhere, or its branch is untested by round trip.
	seen := map[byte]bool{}
	rng := rand.New(rand.NewSource(5))
	for i := 0; i < 200 && len(seen) < 5; i++ {
		row := make([]byte, 24)
		for j := range row {
			switch i % 5 {
			case 0:
				row[j] = byte(rng.Intn(256))
			case 1:
				row[j] = byte(j * 3)
			case 2:
				row[j] = byte(100 + rng.Intn(3))
			case 3:
				row[j] = byte(j * 7 % 11)
			default:
				row[j] = 200
			}
		}
		data := append(append([]byte{}, row...), row...)
		out := pngPredict(append(data, row...), 24, 3)
		for r := 0; r < 3; r++ {
			seen[out[r*25]] = true
		}
	}
	if len(seen) < 3 {
		t.Errorf("only filters %v ever chosen", seen)
	}
}

func FuzzPNGPredictRoundTrip(f *testing.F) {
	f.Add([]byte("hello, predictor world"), uint8(3), uint8(4))
	f.Add([]byte{0, 0, 0, 255, 255, 255, 1, 2, 3}, uint8(1), uint8(3))
	f.Add([]byte{9}, uint8(4), uint8(1))
	f.Fuzz(func(t *testing.T, data []byte, bppIn, colsIn uint8) {
		bpp := int(bppIn)%4 + 1
		cols := int(colsIn)%16 + 1
		rowLen := bpp * cols
		data = data[:len(data)/rowLen*rowLen]
		if len(data) == 0 {
			return
		}
		z := flateCompress(pngPredict(data, rowLen, bpp))
		dict := reader.Dict{
			"Filter": reader.Name("FlateDecode"),
			"DecodeParms": reader.Dict{
				"Predictor": reader.Integer(15), "Colors": reader.Integer(bpp),
				"BitsPerComponent": reader.Integer(8), "Columns": reader.Integer(cols),
			},
		}
		got, _, err := reader.Decode(dict, z, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("round trip differs (bpp=%d cols=%d)", bpp, cols)
		}
	})
}
