package main

import "math"

const canvasSnapThreshold = 8

type canvasGuide struct {
	vertical bool
	pos      float32
}

type canvasSnapRect struct {
	x, y, w, h float64
}

// snapCanvasPosition aligns a dragged page's left/center/right and
// top/middle/bottom edges with other pages (and the canvas origin) within the
// threshold, returning the adjusted position and the guides to draw.
func snapCanvasPosition(pos [2]float64, w, h float64, others []canvasSnapRect, threshold float64) ([2]float64, []canvasGuide) {
	x := pos[0]
	y := pos[1]
	var guides []canvasGuide

	bestXDiff, bestXGuide := math.Inf(1), 0.0
	tryX := func(self, target float64) {
		diff := target - self
		if math.Abs(diff) <= threshold && math.Abs(diff) < math.Abs(bestXDiff) {
			bestXDiff, bestXGuide = diff, target
		}
	}
	tryX(x, 0)
	for _, o := range others {
		for _, self := range []float64{x, x + w/2, x + w} {
			for _, target := range []float64{o.x, o.x + o.w/2, o.x + o.w} {
				tryX(self, target)
			}
		}
	}
	if !math.IsInf(bestXDiff, 1) {
		x = max(0, x+bestXDiff)
		guides = append(guides, canvasGuide{vertical: true, pos: float32(bestXGuide)})
	}

	bestYDiff, bestYGuide := math.Inf(1), 0.0
	tryY := func(self, target float64) {
		diff := target - self
		if math.Abs(diff) <= threshold && math.Abs(diff) < math.Abs(bestYDiff) {
			bestYDiff, bestYGuide = diff, target
		}
	}
	tryY(y, 0)
	for _, o := range others {
		for _, self := range []float64{y, y + h/2, y + h} {
			for _, target := range []float64{o.y, o.y + o.h/2, o.y + o.h} {
				tryY(self, target)
			}
		}
	}
	if !math.IsInf(bestYDiff, 1) {
		y = max(0, y+bestYDiff)
		guides = append(guides, canvasGuide{vertical: false, pos: float32(bestYGuide)})
	}
	return [2]float64{x, y}, guides
}
