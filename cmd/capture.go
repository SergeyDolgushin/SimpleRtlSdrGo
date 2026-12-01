package main

type envelopeCaptureBuffer struct {
	samples []float32
	next    int
	count   int
	total   int64
}

func newEnvelopeCaptureBuffer(capacity int) *envelopeCaptureBuffer {
	if capacity < 1 {
		panic("envelope capture capacity must be positive")
	}
	return &envelopeCaptureBuffer{samples: make([]float32, capacity)}
}

func (b *envelopeCaptureBuffer) Add(samples []float32) {
	for _, sample := range samples {
		b.samples[b.next] = sample
		b.next = (b.next + 1) % len(b.samples)
		if b.count < len(b.samples) {
			b.count++
		}
		b.total++
	}
}

func (b *envelopeCaptureBuffer) Snapshot() ([]float32, int64) {
	samples := make([]float32, b.count)
	oldest := (b.next - b.count + len(b.samples)) % len(b.samples)
	firstSample := b.total - int64(b.count)
	for i := range samples {
		samples[i] = b.samples[(oldest+i)%len(b.samples)]
	}
	return samples, firstSample
}

func (b *envelopeCaptureBuffer) Reset() {
	b.next = 0
	b.count = 0
	b.total = 0
}
