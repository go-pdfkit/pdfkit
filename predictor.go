// Copyright (c) 2026 the go-pdfkit/pdfkit authors. All rights reserved.
// Use of this source code is governed by a BSD-3-Clause license that can be
// found in the LICENSE file at the root of this repository.

package pdfkit

// pngPredict applies the PNG row filters (RFC 2083 §6) to 8-bit samples, the
// byte layout a PDF /FlateDecode stream declares with /Predictor 15
// (ISO 32000-1 §7.4.4.4, Table 8: "values of 10 to 15 ... indicate a PNG
// predictor"; each row is prefixed by its own filter-type byte, so the
// predictor value 15 means "the encoder chose per row").
//
// samples holds h rows of rowLen bytes, each pixel bpp bytes wide. The filter
// of every row is chosen the way libpng's heuristic does it (RFC 2083 §9.6):
// the filtered row whose bytes, read as signed integers, have the smallest sum
// of absolute values. Ties keep the earlier of None, Sub, Up, Average, Paeth.
//
// The result is h*(rowLen+1) bytes. It is fed to the deflater by the caller.
func pngPredict(samples []byte, rowLen, bpp int) []byte {
	if rowLen <= 0 || len(samples) == 0 {
		return nil
	}
	h := len(samples) / rowLen
	out := make([]byte, 0, h*(rowLen+1))
	var cand [5][]byte
	for i := range cand {
		cand[i] = make([]byte, rowLen)
	}
	zero := make([]byte, rowLen)
	prev := zero
	for y := 0; y < h; y++ {
		row := samples[y*rowLen : (y+1)*rowLen]
		filterRows(&cand, row, prev, bpp)
		best, bestSum := 0, -1
		for f := range cand {
			s := absSum(cand[f])
			if bestSum < 0 || s < bestSum {
				best, bestSum = f, s
			}
		}
		out = append(out, byte(best))
		out = append(out, cand[best]...)
		prev = row
	}
	return out
}

// filterRows fills cand[0..4] with row filtered by each PNG filter type.
func filterRows(cand *[5][]byte, row, prev []byte, bpp int) {
	for i, x := range row {
		var a, b, c byte
		if i >= bpp {
			a = row[i-bpp]
			c = prev[i-bpp]
		}
		b = prev[i]
		cand[0][i] = x
		cand[1][i] = x - a
		cand[2][i] = x - b
		cand[3][i] = x - byte((int(a)+int(b))/2)
		cand[4][i] = x - paeth(a, b, c)
	}
}

// absSum is the sum of the bytes of r read as signed integers, absolute value.
func absSum(r []byte) int {
	n := 0
	for _, v := range r {
		if v < 128 {
			n += int(v)
		} else {
			n += 256 - int(v)
		}
	}
	return n
}

// paeth is the Paeth predictor of RFC 2083 §6.6.
func paeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
	if pa <= pb && pa <= pc {
		return a
	}
	if pb <= pc {
		return b
	}
	return c
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// encodeSamples deflates 8-bit samples (colors per pixel, w pixels per row).
// With pred it also deflates them under the PNG predictor and keeps whichever
// stream is smaller: a flat graphic (a slide, a diagram) is often smaller
// without the filters, whose deltas break the long repeats deflate likes, and
// a photograph is several times smaller with them. It returns the stream and
// the /Colors to declare, or 0 when the stream carries no predictor.
func encodeSamples(samples []byte, w, colors int, pred bool) ([]byte, int) {
	plain := flateCompress(samples)
	if !pred {
		return plain, 0
	}
	if p := flateCompress(pngPredict(samples, w*colors, colors)); len(p) < len(plain) {
		return p, colors
	}
	return plain, 0
}
