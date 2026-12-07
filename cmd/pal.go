package main

import (
	"math"
)

const (
	palFieldLines            = 288
	palFrameHeight           = palFieldLines * 2
	palWidth                 = palFrameHeight * 4 / 3
	palLinesPerSec           = 15_625.0
	palSyncThresholdFraction = 0.45
	palLineMinUs             = 3.0
	palLineMaxUs             = 8.0
	palBroadMinUs            = 18.0
	palBroadMaxUs            = 34.0
	palActiveStartUs         = 10.5
	palActiveWidthUs         = 52.0
)

type PALSyncStatus struct {
	LineLocked  bool `json:"lineLocked"`
	FieldLocked bool `json:"fieldLocked"`
}

type PALDiagnostics struct {
	Samples                  int64
	LowLevel                 float64
	HighLevel                float64
	Threshold                float64
	LastValue                float64
	Pulses                   uint64
	LineCandidates           uint64
	BroadCandidates          uint64
	EqualizingCandidates     uint64
	VeryShortPulses          uint64
	GapWidthPulses           uint64
	OverwidePulses           uint64
	AcceptedLines            uint64
	RejectedLineTimes        uint64
	FieldSyncEvents          uint64
	HalfLineIntervals        uint64
	EqualizingHalfIntervals  uint64
	LastLineWidthUs          float64
	LastLineIntervalUs       float64
	LastBroadWidthUs         float64
	LastBroadIntervalUs      float64
	LastEqualizingWidthUs    float64
	LastEqualizingIntervalUs float64
	LastOtherWidthUs         float64
	MaxOtherWidthUs          float64
	LineLocked               bool
	FieldLocked              bool
}

type palLine struct {
	startSample int64
	endSample   int64
	syncLevel   float64
	porchSum    float64
	porchCount  int
	pixels      []float32
	row         int
	parity      int
	capturing   bool
}

type PALDecoder struct {
	sampleRate float64
	linePeriod float64
	samples    int64

	levelReady   bool
	lowLevel     float64
	highLevel    float64
	threshold    float64
	hysteresis   float64 // hysteresis band around threshold
	pulseActive  bool
	pulseStart   int64
	pulseSum     float64
	pulseSamples int
	lastValue    float64

	lineLocked         bool
	haveLineStart      bool
	lineStart          float64
	lineNumber         int64
	lineAcquired       int
	lineRejectStreak   int
	lastLineIntervalUs float64
	halfLineIntervals  uint64

	lastBroadStart          float64
	lastBroadIntervalUs     float64
	broadCount              int
	broadRunActive          bool
	haveEqualizingStart     bool
	lastEqualizingStart     float64
	equalizingHalfIntervals uint64
	fieldSyncPending        bool
	fieldSyncSample         int64
	fieldParity             int
	fieldStartLine          int64
	fieldActive             bool
	fieldReceived           [2]bool
	frame                   []byte
	currentLine             palLine

	lastFieldSample int64
	fieldLocked     bool

	// EMA-smoothed pulse width for stable classification
	emaPulseWidthUs float64
	emaPulseAlpha   float64 // smoothing factor (0..1), higher = more responsive

	windowPulses               uint64
	windowLineCandidates       uint64
	windowBroadCandidates      uint64
	windowEqualizingCandidates uint64
	windowVeryShortPulses      uint64
	windowGapWidthPulses       uint64
	windowOverwidePulses       uint64
	windowAcceptedLines        uint64
	windowRejectedLineTimes    uint64
	windowFieldSyncEvents      uint64
	lastLineWidthUs            float64
	lastBroadWidthUs           float64
	lastEqualizingWidthUs      float64
	lastEqualizingIntervalUs   float64
	lastOtherWidthUs           float64
	maxOtherWidthUs            float64
}

func NewPALDecoder(sampleRate uint32) *PALDecoder {
	rate := float64(sampleRate)
	return &PALDecoder{
		sampleRate:     rate,
		linePeriod:     rate / palLinesPerSec,
		fieldParity:    -1,
		fieldStartLine: -1,
		frame:          make([]byte, palWidth*palFrameHeight),
		emaPulseAlpha:  0.3,
		currentLine: palLine{
			pixels: make([]float32, int(math.Ceil(rate*palActiveWidthUs/1e6))+2),
		},
	}
}

func (d *PALDecoder) Reset() {
	d.samples = 0
	d.levelReady = false
	d.lowLevel = 0
	d.highLevel = 0
	d.threshold = 0
	d.pulseActive = false
	d.pulseStart = 0
	d.pulseSum = 0
	d.pulseSamples = 0
	d.lastValue = 0
	d.lineLocked = false
	d.haveLineStart = false
	d.lineStart = 0
	d.lineNumber = 0
	d.lineAcquired = 0
	d.lineRejectStreak = 0
	d.lastLineIntervalUs = 0
	d.halfLineIntervals = 0
	d.lastBroadStart = 0
	d.lastBroadIntervalUs = 0
	d.broadCount = 0
	d.broadRunActive = false
	d.haveEqualizingStart = false
	d.lastEqualizingStart = 0
	d.equalizingHalfIntervals = 0
	d.fieldSyncPending = false
	d.fieldSyncSample = 0
	d.fieldParity = -1
	d.fieldStartLine = -1
	d.fieldActive = false
	d.fieldReceived = [2]bool{}
	d.lastFieldSample = 0
	d.fieldLocked = false
	d.emaPulseWidthUs = 0
	d.emaPulseAlpha = 0.3
	d.windowPulses = 0
	d.windowLineCandidates = 0
	d.windowBroadCandidates = 0
	d.windowEqualizingCandidates = 0
	d.windowVeryShortPulses = 0
	d.windowGapWidthPulses = 0
	d.windowOverwidePulses = 0
	d.windowAcceptedLines = 0
	d.windowRejectedLineTimes = 0
	d.windowFieldSyncEvents = 0
	d.lastLineWidthUs = 0
	d.lastBroadWidthUs = 0
	d.lastEqualizingWidthUs = 0
	d.lastEqualizingIntervalUs = 0
	d.lastOtherWidthUs = 0
	d.maxOtherWidthUs = 0
	d.currentLine.capturing = false
	d.currentLine.pixels = d.currentLine.pixels[:0]
	for i := range d.frame {
		d.frame[i] = 0
	}
}

func (d *PALDecoder) Process(samples []float32) [][]byte {
	var frames [][]byte
	for _, sample := range samples {
		if d.fieldSyncPending && float64(d.samples-d.fieldSyncSample) > 8*d.linePeriod {
			d.fieldSyncPending = false
		}
		x := float64(sample)
		d.lastValue = x
		d.updateLevels(x)

		if !d.pulseActive && x > d.threshold+d.hysteresis {
			d.pulseActive = true
			d.pulseStart = d.samples
			d.pulseSum = x
			d.pulseSamples = 1
		} else if d.pulseActive {
			if x > d.threshold-d.hysteresis {
				d.pulseSum += x
				d.pulseSamples++
			} else {
				width := float64(d.samples-d.pulseStart) + 1
				mean := d.pulseSum / float64(d.pulseSamples)
				if frame := d.finishPulse(width, mean); frame != nil {
					frames = append(frames, frame)
				}
				d.pulseActive = false
				d.pulseSamples = 0
			}
		}

		if frame := d.captureSample(d.samples, x); frame != nil {
			frames = append(frames, frame)
		}
		d.samples++
	}
	return frames
}

func (d *PALDecoder) updateLevels(x float64) {
	if !d.levelReady {
		d.lowLevel = x
		d.highLevel = x
		d.levelReady = true
	}

	if x < d.lowLevel {
		d.lowLevel += (x - d.lowLevel) * 0.08
	} else {
		d.lowLevel += (x - d.lowLevel) * 0.0002
	}
	if x > d.highLevel {
		d.highLevel += (x - d.highLevel) * 0.08
	} else {
		d.highLevel += (x - d.highLevel) * 0.0002
	}
	if d.highLevel-d.lowLevel < 1e-6 {
		return
	}
	d.threshold = d.lowLevel + palSyncThresholdFraction*(d.highLevel-d.lowLevel)
	// Hysteresis band: ~3% of signal range prevents chatter on noisy edges
	d.hysteresis = 0.03 * (d.highLevel - d.lowLevel)
}

func (d *PALDecoder) finishPulse(width, mean float64) []byte {
	widthUs := width * 1e6 / d.sampleRate
	d.windowPulses++

	// EMA-smooth pulse width for stable classification
	if d.emaPulseWidthUs == 0 {
		d.emaPulseWidthUs = widthUs
	} else {
		d.emaPulseWidthUs += d.emaPulseAlpha * (widthUs - d.emaPulseWidthUs)
	}
	clsWidth := d.emaPulseWidthUs
	if clsWidth >= palBroadMinUs && clsWidth <= palBroadMaxUs {
		d.windowBroadCandidates++
		d.lastBroadWidthUs = widthUs
		// Update EMA only for confirmed broad pulses
		d.emaPulseWidthUs += d.emaPulseAlpha * (widthUs - d.emaPulseWidthUs)
		return d.observeBroadPulse(float64(d.pulseStart))
	}
	if clsWidth >= palLineMinUs && clsWidth <= palLineMaxUs {
		d.windowLineCandidates++
		d.lastLineWidthUs = widthUs
		// Update EMA only for confirmed line pulses
		d.emaPulseWidthUs += d.emaPulseAlpha * (widthUs - d.emaPulseWidthUs)
		d.observeLinePulse(float64(d.pulseStart), mean)
	} else if clsWidth >= 1.5 && clsWidth < palLineMinUs {
		d.windowEqualizingCandidates++
		d.lastEqualizingWidthUs = widthUs
		start := float64(d.pulseStart)
		if d.haveEqualizingStart {
			interval := start - d.lastEqualizingStart
			d.lastEqualizingIntervalUs = interval * 1e6 / d.sampleRate
			if d.isHalfLineInterval(interval) {
				d.equalizingHalfIntervals++
			}
		}
		d.lastEqualizingStart = start
		d.haveEqualizingStart = true
	} else {
		d.lastOtherWidthUs = widthUs
		if widthUs < 1.5 {
			d.windowVeryShortPulses++
		} else if widthUs < palBroadMinUs {
			d.windowGapWidthPulses++
		} else {
			d.windowOverwidePulses++
			if widthUs > d.maxOtherWidthUs {
				d.maxOtherWidthUs = widthUs
			}
		}
	}
	return nil
}

func (d *PALDecoder) isHalfLineInterval(interval float64) bool {
	halfLine := d.linePeriod / 2
	return math.Abs(interval-halfLine) <= 0.2*halfLine
}

func (d *PALDecoder) observeBroadPulse(start float64) []byte {
	if d.broadCount > 0 {
		delta := start - d.lastBroadStart
		d.lastBroadIntervalUs = delta * 1e6 / d.sampleRate
		if d.isHalfLineInterval(delta) {
			d.broadCount++
		} else {
			d.broadCount = 1
			d.broadRunActive = false
		}
	} else {
		d.broadCount = 1
	}
	d.lastBroadStart = start

	if d.broadCount >= 3 && !d.broadRunActive {
		d.broadRunActive = true
		frame := d.completeField()
		d.fieldParity = (d.fieldParity + 1) & 1
		d.fieldStartLine = d.lineNumber + 20
		d.fieldActive = true
		d.fieldLocked = true
		d.lastFieldSample = d.samples
		d.fieldSyncPending = true
		d.fieldSyncSample = d.samples
		d.windowFieldSyncEvents++
		d.currentLine.capturing = false
		d.currentLine.pixels = d.currentLine.pixels[:0]
		return frame
	}
	return nil
}

func (d *PALDecoder) completeField() []byte {
	if !d.fieldActive || d.fieldParity < 0 {
		return nil
	}
	d.fieldReceived[d.fieldParity] = true
	d.fieldActive = false
	if !d.fieldReceived[0] || !d.fieldReceived[1] {
		return nil
	}

	frame := append([]byte(nil), d.frame...)
	for i := range d.frame {
		d.frame[i] = 0
	}
	d.fieldReceived = [2]bool{}
	return frame
}

func (d *PALDecoder) loseFieldLock() {
	d.fieldLocked = false
	d.fieldParity = -1
	d.fieldStartLine = -1
	d.fieldActive = false
	d.fieldReceived = [2]bool{}
	d.fieldSyncPending = false
	d.broadCount = 0
	d.broadRunActive = false
	d.currentLine.capturing = false
	d.currentLine.pixels = d.currentLine.pixels[:0]
	for i := range d.frame {
		d.frame[i] = 0
	}
}

func (d *PALDecoder) observeLinePulse(start, syncLevel float64) {
	if !d.haveLineStart {
		d.lineStart = start
		d.haveLineStart = true
		d.lineRejectStreak = 0
		return
	}
	delta := start - d.lineStart
	d.lastLineIntervalUs = delta * 1e6 / d.sampleRate
	if d.isHalfLineInterval(delta) {
		d.halfLineIntervals++
	}
	lineCount := int64(math.Round(delta / d.linePeriod))
	if lineCount < 1 || lineCount > 8 {
		if d.fieldSyncPending {
			halfCount := int64(math.Round(delta/d.linePeriod - 0.5))
			if halfCount >= 0 && halfCount <= 8 && math.Abs(delta-(float64(halfCount)+0.5)*d.linePeriod) < 0.2*d.linePeriod {
				d.lineStart = start
				d.lineNumber += halfCount + 1
				d.lineAcquired = 1
				d.lineRejectStreak = 0
				d.fieldSyncPending = false
				d.windowAcceptedLines++
				d.acceptLine(start, syncLevel)
				return
			}
		}
		d.rejectLineTime(start, lineCount > 8)
		return
	}

	expected := float64(lineCount) * d.linePeriod
	errorSamples := delta - expected
	if math.Abs(errorSamples) > 0.2*d.linePeriod {
		if d.fieldSyncPending {
			halfCount := int64(math.Round(delta/d.linePeriod - 0.5))
			if halfCount >= 0 && halfCount <= 8 && math.Abs(delta-(float64(halfCount)+0.5)*d.linePeriod) < 0.2*d.linePeriod {
				d.lineStart = start
				d.lineNumber += halfCount + 1
				d.lineAcquired = 1
				d.lineRejectStreak = 0
				d.fieldSyncPending = false
				d.windowAcceptedLines++
				d.acceptLine(start, syncLevel)
				return
			}
		}
		d.rejectLineTime(start, false)
		return
	}

	d.lineStart += expected + 0.18*errorSamples
	d.lineNumber += lineCount
	d.lineAcquired++
	d.lineRejectStreak = 0
	d.windowAcceptedLines++
	if d.lineAcquired >= 4 {
		d.lineLocked = true
	}
	if d.fieldSyncPending {
		d.fieldSyncPending = false
	}
	if d.lineLocked {
		d.acceptLine(start, syncLevel)
	}
}

func (d *PALDecoder) rejectLineTime(start float64, resetAnchor bool) {
	d.windowRejectedLineTimes++
	d.lineRejectStreak++
	if d.lineLocked && !resetAnchor && d.lineRejectStreak < 4 {
		return
	}
	d.lineRejectStreak = 0
	d.lineLocked = false
	d.lineAcquired = 0
	d.lineStart = start
	d.haveLineStart = true
}

func (d *PALDecoder) acceptLine(start, syncLevel float64) {
	if d.fieldParity < 0 || d.fieldStartLine < 0 || !d.fieldActive {
		return
	}
	row := d.lineNumber - d.fieldStartLine
	if row < 0 || row >= palFieldLines {
		return
	}

	line := &d.currentLine
	line.startSample = int64(math.Round(start))
	line.endSample = line.startSample + int64(math.Round(d.sampleRate*(palActiveStartUs+palActiveWidthUs)/1e6))
	line.syncLevel = syncLevel
	line.porchSum = 0
	line.porchCount = 0
	line.row = int(row)
	line.parity = d.fieldParity
	line.capturing = true
	line.pixels = line.pixels[:0]
}

func (d *PALDecoder) captureSample(index int64, value float64) []byte {
	line := &d.currentLine
	if !line.capturing {
		if d.fieldLocked && d.samples-d.lastFieldSample > int64(d.sampleRate*0.8) {
			d.loseFieldLock()
		}
		return nil
	}

	porchStart := line.startSample + int64(d.sampleRate*6.0/1e6)
	porchEnd := line.startSample + int64(d.sampleRate*9.5/1e6)
	activeStart := line.startSample + int64(d.sampleRate*palActiveStartUs/1e6)
	if index >= porchStart && index < porchEnd {
		line.porchSum += value
		line.porchCount++
	}
	if index >= activeStart && index < line.endSample {
		line.pixels = append(line.pixels, float32(value))
	}
	if index < line.endSample {
		return nil
	}

	line.capturing = false
	if len(line.pixels) < 2 {
		return nil
	}
	blank := line.syncLevel
	if line.porchCount > 0 {
		blank = line.porchSum / float64(line.porchCount)
	}
	white := blank - 2.5*(line.syncLevel-blank)
	if white < d.lowLevel {
		white = d.lowLevel
	}
	if white >= blank {
		return nil
	}

	y := 2*line.row + line.parity
	dst := d.frame[y*palWidth : (y+1)*palWidth]
	last := len(line.pixels) - 1
	for x := 0; x < palWidth; x++ {
		position := float64(x) * float64(last) / float64(palWidth-1)
		left := int(position)
		right := min(left+1, last)
		fraction := position - float64(left)
		level := float64(line.pixels[left])*(1-fraction) + float64(line.pixels[right])*fraction
		// luma := (blank - level) / (blank - white)
		// luma = math.Max(0, math.Min(1, luma))
		// dst[x] = uint8(math.Round(luma * 255))
		luma := (blank - level) / (blank - white)
		luma = math.Max(0, math.Min(1, luma))
		// Enhance mid-tones with a gamma-like curve
		luma = math.Pow(luma, 0.8)
		dst[x] = uint8(math.Round(luma * 255))
	}

	return nil
}

func (d *PALDecoder) SyncStatus() PALSyncStatus {
	return PALSyncStatus{
		LineLocked:  d.lineLocked,
		FieldLocked: d.fieldLocked,
	}
}

func (d *PALDecoder) CurrentThreshold() float64 {
	return d.threshold
}

func (d *PALDecoder) TakeDiagnostics() PALDiagnostics {
	report := PALDiagnostics{
		Samples:                  d.samples,
		LowLevel:                 d.lowLevel,
		HighLevel:                d.highLevel,
		Threshold:                d.threshold,
		LastValue:                d.lastValue,
		Pulses:                   d.windowPulses,
		LineCandidates:           d.windowLineCandidates,
		BroadCandidates:          d.windowBroadCandidates,
		EqualizingCandidates:     d.windowEqualizingCandidates,
		VeryShortPulses:          d.windowVeryShortPulses,
		GapWidthPulses:           d.windowGapWidthPulses,
		OverwidePulses:           d.windowOverwidePulses,
		AcceptedLines:            d.windowAcceptedLines,
		RejectedLineTimes:        d.windowRejectedLineTimes,
		FieldSyncEvents:          d.windowFieldSyncEvents,
		HalfLineIntervals:        d.halfLineIntervals,
		EqualizingHalfIntervals:  d.equalizingHalfIntervals,
		LastLineWidthUs:          d.lastLineWidthUs,
		LastLineIntervalUs:       d.lastLineIntervalUs,
		LastBroadWidthUs:         d.lastBroadWidthUs,
		LastBroadIntervalUs:      d.lastBroadIntervalUs,
		LastEqualizingWidthUs:    d.lastEqualizingWidthUs,
		LastEqualizingIntervalUs: d.lastEqualizingIntervalUs,
		LastOtherWidthUs:         d.lastOtherWidthUs,
		MaxOtherWidthUs:          d.maxOtherWidthUs,
		LineLocked:               d.lineLocked,
		FieldLocked:              d.fieldLocked,
	}
	d.windowPulses = 0
	d.windowLineCandidates = 0
	d.windowBroadCandidates = 0
	d.windowEqualizingCandidates = 0
	d.windowVeryShortPulses = 0
	d.windowGapWidthPulses = 0
	d.windowOverwidePulses = 0
	d.windowAcceptedLines = 0
	d.windowRejectedLineTimes = 0
	d.windowFieldSyncEvents = 0
	d.halfLineIntervals = 0
	d.equalizingHalfIntervals = 0
	d.maxOtherWidthUs = 0
	return report
}
