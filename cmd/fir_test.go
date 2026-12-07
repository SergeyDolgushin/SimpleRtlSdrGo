package main

import (
	"math"
	"testing"
)

func TestNewFIRFilterRejectsZero(t *testing.T) {
	_, err := NewFIRFilter(0)
	if err == nil {
		t.Fatal("expected error for N=0")
	}
	_, err = NewFIRFilter(-1)
	if err == nil {
		t.Fatal("expected error for N=-1")
	}
}

func TestFIRFilterMovingAverage(t *testing.T) {
	f, err := NewFIRFilter(5)
	if err != nil {
		t.Fatal(err)
	}

	// Feed 10 samples with increasing values → warm-up then full window
	input := []float32{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	out := make([]float32, 10)
	if err := f.Process(input, out); err != nil {
		t.Fatal(err)
	}
	// Warm-up: partial window averages
	want := []float32{1, 1.5, 2, 2.5, 3, 4, 5, 6, 7, 8}
	for i, v := range out {
		if math.Abs(float64(v-want[i])) > 1e-4 {
			t.Errorf("out[%d] = %v, want %v", i, v, want[i])
		}
	}
}

func TestFIRFilterCircularBuffer(t *testing.T) {
	f, err := NewFIRFilter(3)
	if err != nil {
		t.Fatal(err)
	}

	// First block: [1, 2, 3] → outputs [1, 1.5, 2]
	in1 := []float32{1, 2, 3}
	out1 := make([]float32, 3)
	if err := f.Process(in1, out1); err != nil {
		t.Fatal(err)
	}
	if out1[0] != 1 {
		t.Errorf("out1[0] = %v, want 1", out1[0])
	}
	if out1[1] != 1.5 {
		t.Errorf("out1[1] = %v, want 1.5", out1[1])
	}
	if out1[2] != 2 {
		t.Errorf("out1[2] = %v, want 2", out1[2])
	}

	// Second block: [4, 5] → outputs [2, 3] (sliding window: [2,3,4], [3,4,5])
	in2 := []float32{4, 5}
	out2 := make([]float32, 2)
	if err := f.Process(in2, out2); err != nil {
		t.Fatal(err)
	}
	if math.Abs(float64(out2[0]-3)) > 1e-5 {
		t.Errorf("out2[0] = %v, want 3", out2[0])
	}
	if math.Abs(float64(out2[1]-4)) > 1e-5 {
		t.Errorf("out2[1] = %v, want 4", out2[1])
	}
}

func TestFIRFilterReset(t *testing.T) {
	f, err := NewFIRFilter(4)
	if err != nil {
		t.Fatal(err)
	}

	_ = []float32{1, 2, 3, 4, 5}
	out := make([]float32, 5)
	f.Process([]float32{1, 2, 3, 4, 5}, out)

	f.Reset()

	// After reset, first sample should be equal to input (warm-up)
	out2 := make([]float32, 3)
	f.Process([]float32{10, 20, 30}, out2)
	if out2[0] != 10 {
		t.Errorf("after reset, out[0] = %v, want 10", out2[0])
	}
}

func TestFIRFilterLastOutput(t *testing.T) {
	f, err := NewFIRFilter(3)
	if err != nil {
		t.Fatal(err)
	}
	if f.LastOutput() != 0 {
		t.Errorf("before processing, LastOutput = %v, want 0", f.LastOutput())
	}

	f.Process([]float32{1, 2, 3}, make([]float32, 3))
	if f.LastOutput() != 3 {
		t.Errorf("after processing, LastOutput = %v, want 3", f.LastOutput())
	}
}

func TestFIRFilterOutputBufferTooSmall(t *testing.T) {
	f, err := NewFIRFilter(3)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]float32, 2)
	err = f.Process([]float32{1, 2, 3, 4}, out)
	if err == nil {
		t.Fatal("expected error for small output buffer")
	}
}

func TestNewFIRBank(t *testing.T) {
	bank, err := NewFIRBank(2048000)
	if err != nil {
		t.Fatal(err)
	}
	if bank.equalizing == nil || bank.line == nil || bank.broad == nil {
		t.Fatal("FIRBank has nil filter")
	}
	// At 2.048 MSPS:
	// eq:  2048000 * 2.3e-6 ≈ 4.7 → 5
	// line: 2048000 * 5.0e-6 ≈ 10.24 → 10
	// broad: 2048000 * 24.0e-6 ≈ 49.15 → 49
	if bank.equalizing.n != 5 {
		t.Errorf("eq N = %d, want 5", bank.equalizing.n)
	}
	if bank.line.n != 10 {
		t.Errorf("line N = %d, want 10", bank.line.n)
	}
	if bank.broad.n != 49 {
		t.Errorf("broad N = %d, want 49", bank.broad.n)
	}
}

func TestFIRBankProcess(t *testing.T) {
	bank, err := NewFIRBank(2048000)
	if err != nil {
		t.Fatal(err)
	}

	input := make([]float32, 100)
	for i := range input {
		input[i] = float32(i) * 0.1
	}
	eqOut := make([]float32, 100)
	lineOut := make([]float32, 100)
	broadOut := make([]float32, 100)

	if err := bank.Process(input, eqOut, lineOut, broadOut); err != nil {
		t.Fatal(err)
	}

	// All outputs should be non-zero after warm-up
	if eqOut[99] == 0 || lineOut[99] == 0 || broadOut[99] == 0 {
		t.Error("expected non-zero outputs after processing")
	}
}

func TestFIRBankReset(t *testing.T) {
	bank, err := NewFIRBank(2048000)
	if err != nil {
		t.Fatal(err)
	}

	input := make([]float32, 50)
	for i := range input {
		input[i] = 1.0
	}
	eqOut := make([]float32, 50)
	bank.Process(input, eqOut, make([]float32, 50), make([]float32, 50))

	bank.Reset()

	// After reset, first output should be equal to input
	eqOut2 := make([]float32, 5)
	bank.Process([]float32{2, 3, 4, 5, 6}, eqOut2, make([]float32, 5), make([]float32, 5))
	if eqOut2[0] != 2 {
		t.Errorf("after reset, eqOut[0] = %v, want 2", eqOut2[0])
	}
}

func TestFIRResponseSnapshot(t *testing.T) {
	bank, err := NewFIRBank(2048000)
	if err != nil {
		t.Fatal(err)
	}

	// Process some data to fill buffers
	input := make([]float32, 60)
	for i := range input {
		input[i] = float32(i) * 0.5
	}
	eqOut := make([]float32, 60)
	lineOut := make([]float32, 60)
	broadOut := make([]float32, 60)
	bank.Process(input, eqOut, lineOut, broadOut)

	resp := bank.SnapshotResponse()
	if resp == nil {
		t.Fatal("expected non-nil FIRResponse")
	}
	if resp.EqN != 5 {
		t.Errorf("resp.EqN = %d, want 5", resp.EqN)
	}
	if resp.LineN != 10 {
		t.Errorf("resp.LineN = %d, want 10", resp.LineN)
	}
	if resp.RawInput == nil || len(resp.RawInput) == 0 {
		t.Error("expected non-empty RawInput")
	}
	if resp.Equalizing == nil || len(resp.Equalizing) == 0 {
		t.Error("expected non-empty Equalizing")
	}
	if resp.Line == nil || len(resp.Line) == 0 {
		t.Error("expected non-empty Line")
	}
	if resp.Broad == nil || len(resp.Broad) == 0 {
		t.Error("expected non-empty Broad")
	}
}

func TestFIRResponseSnapshotBeforeWarmup(t *testing.T) {
	bank, err := NewFIRBank(2048000)
	if err != nil {
		t.Fatal(err)
	}

	resp := bank.SnapshotResponse()
	if resp == nil {
		t.Fatal("expected non-nil FIRResponse")
	}
	if resp.RawInput != nil {
		t.Error("expected nil RawInput before any processing")
	}
}

func TestFIRBankThreadSafety(t *testing.T) {
	bank, err := NewFIRBank(2048000)
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		input := make([]float32, 100)
		eqOut := make([]float32, 100)
		lineOut := make([]float32, 100)
		broadOut := make([]float32, 100)
		for i := 0; i < 1000; i++ {
			_ = bank.Process(input, eqOut, lineOut, broadOut)
		}
		done <- struct{}{}
	}()

	go func() {
		for i := 0; i < 1000; i++ {
			bank.SnapshotResponse()
		}
		done <- struct{}{}
	}()

	<-done
	<-done
}
