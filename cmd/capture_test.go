package main

import (
	"reflect"
	"testing"
)

func TestEnvelopeCaptureBufferKeepsNewestSamplesInOrder(t *testing.T) {
	buffer := newEnvelopeCaptureBuffer(4)
	buffer.Add([]float32{0, 1, 2})
	buffer.Add([]float32{3, 4, 5})

	samples, firstSample := buffer.Snapshot()
	if !reflect.DeepEqual(samples, []float32{2, 3, 4, 5}) || firstSample != 2 {
		t.Fatalf("snapshot = %v, first sample = %d", samples, firstSample)
	}

	buffer.Reset()
	samples, firstSample = buffer.Snapshot()
	if len(samples) != 0 || firstSample != 0 {
		t.Fatalf("snapshot after reset = %v, first sample = %d", samples, firstSample)
	}
}
