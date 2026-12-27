// Copyright (c) 2026 the go-pdfkit/pdfkit authors. All rights reserved.
// Use of this source code is governed by a BSD-3-Clause license that can be
// found in the LICENSE file at the root of this repository.

package pdfkit

import "testing"

// TestDescriptorExtents reads /Ascent, /Descent and /CapHeight back from a
// written document. The synthetic font has 1000 units per em, so the values are
// the font's own.
func TestDescriptorExtents(t *testing.T) {
	for _, c := range []struct {
		name                       string
		o                          synthOpts
		ascent, descent, capHeight int64
	}{
		{"typo pair over hhea",
			synthOpts{withOS2: true, capHeight: 600, typoAscender: 750, typoDescender: -250}, 750, -250, 600},
		{"no OS/2",
			synthOpts{}, 800, -200, 800},
		{"typo pair zero",
			synthOpts{withOS2: true, capHeight: 600}, 800, -200, 600},
		{"typo ascender negative",
			synthOpts{withOS2: true, typoAscender: -750, typoDescender: -250}, 800, -250, 800},
		{"typo descender positive",
			synthOpts{withOS2: true, typoAscender: 750, typoDescender: 250}, 750, -200, 750},
		{"no cap height takes the written ascent",
			synthOpts{withOS2: true, typoAscender: 750, typoDescender: -250}, 750, -250, 750},
		{"hhea signs wrong too",
			synthOpts{hheaAscender: -810, hheaDescender: 210}, 810, -210, 810},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, err := LoadFont(synthTTF(c.o))
			if err != nil {
				t.Fatal(err)
			}
			doc := New(Options{})
			p := doc.AddPage(A4)
			p.SetFont(f, 12)
			if err := p.Text(72, 700, "H"); err != nil {
				t.Fatal(err)
			}
			r := reopen(t, doc)
			desc := firstFontDict(r).Key("DescendantFonts").Index(0).Key("FontDescriptor")
			for _, v := range []struct {
				key  string
				want int64
			}{{"Ascent", c.ascent}, {"Descent", c.descent}, {"CapHeight", c.capHeight}} {
				if got := desc.Key(v.key).Int64(); got != v.want {
					t.Errorf("%s = %d, want %d", v.key, got, v.want)
				}
			}
		})
	}
}
