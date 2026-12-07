package main

import (
	"fmt"
	"math"
	"sync"
)

// FIRFilter implements a fixed-coefficient FIR filter (moving average).
// Coefficients are all equal to 1/N for a rectangular window.
type FIRFilter struct {
	buffer []float32 // circular buffer
	head   int       // current write position
	count  int       // number of valid samples in buffer
	sum    float64   // running sum for O(1) update
	n      int       // filter length (number of coefficients)
}

// NewFIRFilter creates a FIR filter with N equal coefficients (moving average).
// Returns an error if N < 1.
func NewFIRFilter(n int) (*FIRFilter, error) {
	if n < 1 {
		return nil, fmt.Errorf("FIR filter length must be >= 1, got %d", n)
	}
	return &FIRFilter{
		buffer: make([]float32, n),
		n:      n,
	}, nil
}

// Process applies the FIR filter to input samples, writing results to out.
// Both slices must have the same length. The filter state is preserved between calls.
// For the first N samples (warm-up), the filter uses available samples only.
func (f *FIRFilter) Process(in []float32, out []float32) error {
	if len(out) < len(in) {
		return fmt.Errorf("FIR output buffer too small")
	}

	for i, sample := range in {
		if f.count == len(f.buffer) {
			f.sum -= float64(f.buffer[f.head])
		} else {
			f.count++
		}
		f.buffer[f.head] = sample
		f.sum += float64(sample)
		f.head = (f.head + 1) % len(f.buffer)
		out[i] = float32(f.sum / float64(f.count))
	}
	return nil
}

// Reset clears the filter state.
func (f *FIRFilter) Reset() {
	for i := range f.buffer {
		f.buffer[i] = 0
	}
	f.head = 0
	f.count = 0
	f.sum = 0
}

// LastOutput returns the most recent filtered value (0 if no output yet).
func (f *FIRFilter) LastOutput() float32 {
	if f.count == 0 {
		return 0
	}
	// head points to the next write position; newest sample is at (head-1)
	idx := (f.head - 1 + len(f.buffer)) % len(f.buffer)
	return f.buffer[idx]
}

// FIRBank holds three parallel FIR filters for equalizing, line, and broad sync pulses.
type FIRBank struct {
	mu         sync.RWMutex
	equalizing *FIRFilter
	line       *FIRFilter
	broad      *FIRFilter
}

// NewFIRBank creates a bank of 3 FIR filters tuned to PAL sync pulse durations.
// At 2.048 MSPS:
//   equalizing: N=5  (2.44 μs)
//   line:       N=10 (4.88 μs)
//   broad:      N=50 (24.4 μs)
func NewFIRBank(sampleRate uint32) (*FIRBank, error) {
	rate := float64(sampleRate)
	nEq := int(math.Round(rate * 2.3e-6))
	nLine := int(math.Round(rate * 5.0e-6))
	nBroad := int(math.Round(rate * 24.0e-6))
	if nEq < 1 {
		nEq = 1
	}
	if nLine < 1 {
		nLine = 1
	}
	if nBroad < 1 {
		nBroad = 1
	}
	eq, err := NewFIRFilter(nEq)
	if err != nil {
		return nil, err
	}
	line, err := NewFIRFilter(nLine)
	if err != nil {
		return nil, err
	}
	broad, err := NewFIRFilter(nBroad)
	if err != nil {
		return nil, err
	}
	return &FIRBank{
		equalizing: eq,
		line:       line,
		broad:      broad,
	}, nil
}

// Process applies all three filters and returns filtered outputs.
func (b *FIRBank) Process(in []float32, outEq, outLine, outBroad []float32) error {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if err := b.equalizing.Process(in, outEq); err != nil {
		return err
	}
	if err := b.line.Process(in, outLine); err != nil {
		return err
	}
	return b.broad.Process(in, outBroad)
}

// Reset resets all filters.
func (b *FIRBank) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.equalizing.Reset()
	b.line.Reset()
	b.broad.Reset()
}

// FIRResponse holds the current state of all three filter responses for visualization.
type FIRResponse struct {
	Type   string    `json:"type"`
	EqN    int       `json:"eqN"`
	LineN  int       `json:"lineN"`
	BroadN int       `json:"broadN"`
	// RawInput: last N samples of raw envelope input (from broadest filter buffer)
	RawInput []float32 `json:"rawInput,omitempty"`
	// Equalizing: last N_eq samples from equalizing filter input buffer
	Equalizing []float32 `json:"equalizing,omitempty"`
	// Line: last N_line samples from line filter input buffer
	Line []float32 `json:"line,omitempty"`
	// Broad: last N_broad samples from broad filter input buffer
	Broad []float32 `json:"broad,omitempty"`
}

// SnapshotResponse captures the current filter input buffers for visualization.
// This allows the GUI to see what the filters are "seeing".
func (b *FIRBank) SnapshotResponse() *FIRResponse {
	b.mu.RLock()
	defer b.mu.RUnlock()

	nEq := b.equalizing.n
	nLine := b.line.n
	nBroad := b.broad.n

	resp := &FIRResponse{
		Type:   "firResponse",
		EqN:    nEq,
		LineN:  nLine,
		BroadN: nBroad,
	}

	// Copy circular buffers in chronological order (oldest first)
	resp.RawInput = copyCircularBuffer(b.broad.buffer, b.broad.head, b.broad.count)
	resp.Equalizing = copyCircularBuffer(b.equalizing.buffer, b.equalizing.head, b.equalizing.count)
	resp.Line = copyCircularBuffer(b.line.buffer, b.line.head, b.line.count)
	resp.Broad = copyCircularBuffer(b.broad.buffer, b.broad.head, b.broad.count)

	return resp
}

// copyCircularBuffer copies the circular buffer in chronological order.
// head points to the next write position; elements are written before head.
// count is the number of valid elements (may be less than len(buf) during warm-up).
func copyCircularBuffer(buf []float32, head, count int) []float32 {
	if count == 0 {
		return nil
	}
	result := make([]float32, count)
	start := (head - count + len(buf)) % len(buf)
	for i := 0; i < count; i++ {
		result[i] = buf[(start+i)%len(buf)]
	}
	return result
}
