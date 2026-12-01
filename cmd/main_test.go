package main

import (
	"reflect"
	"testing"
)

func TestMovingAveragePreservesStateAcrossBlocks(t *testing.T) {
	filter, err := NewMovingAverage(3)
	if err != nil {
		t.Fatal(err)
	}

	first := make([]float32, 2)
	if err := filter.Process([]complex64{1, 1i}, first); err != nil {
		t.Fatal(err)
	}
	second := make([]float32, 2)
	if err := filter.Process([]complex64{1, 1}, second); err != nil {
		t.Fatal(err)
	}

	want := []float32{1, 1, (1 + 1 + 1) / 3, 1}
	got := []float32{first[0], first[1], second[0], second[1]}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("filter outputs = %v, want %v", got, want)
	}

	filter.Reset()
	resetOutput := make([]float32, 1)
	if err := filter.Process([]complex64{1}, resetOutput); err != nil {
		t.Fatal(err)
	}
	if resetOutput[0] != 1 {
		t.Fatalf("first output after reset = %v, want 1", resetOutput[0])
	}
}

func TestEnvelopeBatchEmitsMinMaxPerBucket(t *testing.T) {
	batch := newEnvelopeBatch(2, 3)
	for i, value := range []float32{4, 1, 3, 8, 2, 6} {
		done := batch.Add(value)
		if got, want := done, i == 5; got != want {
			t.Fatalf("Add(%v) completed = %v, want %v", value, got, want)
		}
	}

	want := [][2]float32{{1, 4}, {2, 8}}
	if got := batch.Values(); !reflect.DeepEqual(got, want) {
		t.Fatalf("batch values = %v, want %v", got, want)
	}
}
