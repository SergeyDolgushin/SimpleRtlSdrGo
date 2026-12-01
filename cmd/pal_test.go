package main

import "testing"

func TestPALDecoderDetectsLineAndFieldSync(t *testing.T) {
	const (
		rateHz = 2_000_000
		lineN  = 128
		lines  = 80
	)
	samples := smoothPALTestSignal(makePALTestSignal(lines, lineN, []int{20}))
	decoder := NewPALDecoder(rateHz)
	for start := 0; start < len(samples); start += 997 {
		end := min(start+997, len(samples))
		decoder.Process(samples[start:end])
	}

	status := decoder.SyncStatus()
	if !status.LineLocked {
		t.Fatal("line sync was not acquired")
	}
	if !status.FieldLocked {
		t.Fatal("field sync was not acquired")
	}
	diagnostics := decoder.TakeDiagnostics()
	if diagnostics.Pulses == 0 || diagnostics.LineCandidates == 0 || diagnostics.BroadCandidates == 0 {
		t.Fatalf("diagnostics did not count pulse classes: %+v", diagnostics)
	}
	if diagnostics.AcceptedLines == 0 || diagnostics.FieldSyncEvents == 0 {
		t.Fatalf("diagnostics did not count synchronization: %+v", diagnostics)
	}
	if diagnostics.LastLineWidthUs <= 0 || diagnostics.LastBroadWidthUs <= 0 || diagnostics.LastBroadIntervalUs <= 0 {
		t.Fatalf("diagnostics did not record pulse timing: %+v", diagnostics)
	}
	if next := decoder.TakeDiagnostics(); next.Pulses != 0 || !next.LineLocked || !next.FieldLocked {
		t.Fatalf("diagnostics snapshot did not reset counters or preserve lock state: %+v", next)
	}

	decoder.Reset()
	if status := decoder.SyncStatus(); status.LineLocked || status.FieldLocked {
		t.Fatalf("sync state after reset = %+v, want unlocked", status)
	}
}

func TestPALDecoderReportsEqualizingAndOverwidePulses(t *testing.T) {
	decoder := NewPALDecoder(2_000_000)
	for _, start := range []int64{0, 64, 128, 168} {
		decoder.pulseStart = start
		decoder.finishPulse(5, 0.82)
	}
	decoder.pulseStart = 200
	decoder.finishPulse(80, 0.82)

	diagnostics := decoder.TakeDiagnostics()
	if diagnostics.EqualizingCandidates != 4 || diagnostics.EqualizingHalfIntervals != 2 {
		t.Fatalf("equalizing diagnostics = %+v, want 4 candidates and 2 half-line intervals", diagnostics)
	}
	if diagnostics.OverwidePulses != 1 || diagnostics.MaxOtherWidthUs != 40 {
		t.Fatalf("overwide diagnostics = %+v, want one 40us pulse", diagnostics)
	}

	next := decoder.TakeDiagnostics()
	if next.EqualizingCandidates != 0 || next.EqualizingHalfIntervals != 0 || next.OverwidePulses != 0 || next.MaxOtherWidthUs != 0 {
		t.Fatalf("diagnostic window was not reset: %+v", next)
	}
}

func TestPALDecoderClearsStaleFieldAfterSyncTimeout(t *testing.T) {
	decoder := NewPALDecoder(2_000_000)
	for i := range decoder.frame {
		decoder.frame[i] = 255
	}
	decoder.fieldLocked = true
	decoder.fieldParity = 1
	decoder.fieldStartLine = 20
	decoder.fieldActive = true
	decoder.fieldReceived[0] = true
	decoder.fieldSyncPending = true
	decoder.broadCount = 5
	decoder.broadRunActive = true
	decoder.samples = int64(decoder.sampleRate * 0.81)

	decoder.captureSample(decoder.samples, 0)

	if decoder.fieldLocked || decoder.fieldActive || decoder.fieldParity != -1 ||
		decoder.fieldStartLine != -1 || decoder.fieldReceived != [2]bool{} ||
		decoder.fieldSyncPending || decoder.broadCount != 0 || decoder.broadRunActive ||
		decoder.currentLine.capturing {
		t.Fatal("field state was not cleared after sync timeout")
	}
	for _, pixel := range decoder.frame {
		if pixel != 0 {
			t.Fatal("partial frame buffer was not cleared after sync timeout")
		}
	}
}

func TestPALDecoderIgnoresEarlyPulseWithoutLosingLinePhase(t *testing.T) {
	decoder := NewPALDecoder(2_000_000)
	decoder.lineLocked = true
	decoder.haveLineStart = true
	decoder.lineStart = 100
	decoder.lineNumber = 10
	decoder.lineAcquired = 8

	decoder.observeLinePulse(164, 0.2)
	if !decoder.lineLocked || decoder.lineStart != 100 || decoder.lineAcquired != 8 {
		t.Fatal("early pulse disturbed the locked line phase")
	}

	decoder.observeLinePulse(228, 0.2)
	if !decoder.lineLocked || decoder.lineNumber != 11 || decoder.windowAcceptedLines != 1 {
		t.Fatalf("line lock was not maintained after rejecting noise: %+v", decoder)
	}
	if decoder.windowRejectedLineTimes != 1 {
		t.Fatalf("rejected line times = %d, want 1", decoder.windowRejectedLineTimes)
	}

	for _, start := range []float64{292, 293, 294, 295} {
		decoder.observeLinePulse(start, 0.2)
	}
	if decoder.lineLocked || decoder.lineStart != 295 {
		t.Fatal("stale line phase was not released after repeated timing errors")
	}
}

func TestPALDecoderBuildsFrameFromTwoFields(t *testing.T) {
	const (
		rateHz = 2_000_000
		lineN  = 128
		lines  = 660
	)
	samples := smoothPALTestSignal(makePALTestSignal(lines, lineN, []int{20, 332, 644}))
	decoder := NewPALDecoder(rateHz)
	var frames [][]byte
	for start := 0; start < len(samples); start += 2048 {
		end := min(start+2048, len(samples))
		frames = append(frames, decoder.Process(samples[start:end])...)
	}

	if len(frames) == 0 {
		t.Fatal("decoder did not produce a frame")
	}
	if got, want := len(frames[0]), palWidth*palFrameHeight; got != want {
		t.Fatalf("frame size = %d, want %d", got, want)
	}
	minimum, maximum := uint8(255), uint8(0)
	for _, pixel := range frames[0] {
		if pixel < minimum {
			minimum = pixel
		}
		if pixel > maximum {
			maximum = pixel
		}
	}
	if maximum <= minimum {
		t.Fatalf("frame has no luminance variation: min=%d max=%d", minimum, maximum)
	}
}

func makePALTestSignal(lines, lineSamples int, fieldStarts []int) []float32 {
	samples := make([]float32, lines*lineSamples)
	for i := range samples {
		samples[i] = 0.06
	}
	for line := 0; line < lines; line++ {
		start := line * lineSamples
		for i := 21; i < 120; i++ {
			value := 0.06 - 0.03*float32(i-21)/99
			if (line/16)%2 == 1 {
				value = 0.03 + 0.03*float32(i-21)/99
			}
			samples[start+i] = value
		}
		for i := 0; i < 9; i++ {
			samples[start+i] = 0.2
		}
	}

	for _, line := range fieldStarts {
		start := line*lineSamples + 16
		for pulse := 0; pulse < 5; pulse++ {
			pulseStart := start + pulse*lineSamples/2
			for i := 0; i < 54 && pulseStart+i < len(samples); i++ {
				samples[pulseStart+i] = 0.2
			}
		}
	}
	return samples
}

func smoothPALTestSignal(samples []float32) []float32 {
	smoothed := make([]float32, len(samples))
	var sum float64
	for i, sample := range samples {
		sum += float64(sample)
		if i >= 5 {
			sum -= float64(samples[i-5])
		}
		count := min(i+1, 5)
		smoothed[i] = float32(sum / float64(count))
	}
	return smoothed
}
