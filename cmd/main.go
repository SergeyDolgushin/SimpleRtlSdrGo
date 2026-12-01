package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"os/signal"
	"time"

	"rtlsdr/internal/sdr"
	"rtlsdr/internal/sdr/rtlsdr/purego"
)

const (
	sampleRateHz      = uint32(2_048_000)
	chartBins         = 1024
	chartRateHz       = 20
	captureDurationMs = 80
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() (retErr error) {
	freqHz := flag.Uint64("freq-hz", 0, "центральная частота приёма в герцах")
	listenAddr := flag.String("listen", "0.0.0.0:8080", "адрес веб-сервера (0.0.0.0 открывает доступ из локальной сети)")
	flag.Parse()

	if *freqHz == 0 || *freqHz > uint64(^uint32(0)) {
		return fmt.Errorf("-freq-hz должен быть в диапазоне 1..%d", ^uint32(0))
	}

	driver := &purego.Driver{}
	devices, err := driver.Enumerate()
	if err != nil {
		return fmt.Errorf("поиск RTL-SDR: %w", err)
	}
	if len(devices) == 0 {
		return fmt.Errorf("RTL-SDR не найден")
	}

	dev, err := driver.Open(0)
	if err != nil {
		return fmt.Errorf("открытие RTL-SDR: %w", err)
	}
	defer func() {
		if err := dev.Close(); err != nil && retErr == nil {
			retErr = fmt.Errorf("закрытие RTL-SDR: %w", err)
		}
	}()

	if err := dev.SetSampleRate(sampleRateHz); err != nil {
		return fmt.Errorf("настройка частоты дискретизации: %w", err)
	}
	if err := dev.SetCenterFreq(uint32(*freqHz)); err != nil {
		return fmt.Errorf("настройка частоты %d Hz: %w", *freqHz, err)
	}

	actualRate := sampleRateHz
	if rateReader, ok := dev.(interface {
		ActualSampleRate() (uint32, error)
	}); ok {
		actualRate, err = rateReader.ActualSampleRate()
		if err != nil {
			return fmt.Errorf("чтение фактической частоты дискретизации: %w", err)
		}
	}
	bucketWidth := int(actualRate) / (chartRateHz * chartBins)
	if bucketWidth < 1 {
		return fmt.Errorf("частота дискретизации %d Hz слишком мала для графика", actualRate)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	iqStream, err := dev.StreamIQ(ctx)
	if err != nil {
		return fmt.Errorf("запуск IQ-потока: %w", err)
	}

	hub := newEnvelopeHub(uint32(*freqHz), actualRate)
	currentFrequencyHz := uint32(*freqHz)
	tuneRequests := make(chan tuneRequest)
	captureRequests := make(chan captureRequest)
	server, err := startWebServer(*listenAddr, hub, tuneRequests, captureRequests)
	if err != nil {
		return err
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil && retErr == nil {
			retErr = fmt.Errorf("остановка веб-сервера: %w", err)
		}
	}()

	filter, err := NewMovingAverage(5)
	if err != nil {
		return err
	}
	videoDecoder := NewPALDecoder(actualRate)
	captureBuffer := newEnvelopeCaptureBuffer(int(actualRate) * captureDurationMs / 1000)
	batch := newEnvelopeBatch(chartBins, bucketWidth)
	settleSamples := 0
	diagnosticTicker := time.NewTicker(time.Second)
	defer diagnosticTicker.Stop()
	lastDiagnosticSampleCount := int64(0)

	fmt.Printf("Приём: %d Hz, %d samples/s; интерфейс: http://%s/\n",
		*freqHz, actualRate, *listenAddr)

	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-server.Errors:
			return fmt.Errorf("веб-сервер: %w", err)
		case req := <-captureRequests:
			samples, firstSample := captureBuffer.Snapshot()
			result := captureMessage{
				Type:         "capture",
				SampleRateHz: actualRate,
				FrequencyHz:  currentFrequencyHz,
				FirstSample:  firstSample,
				Threshold:    videoDecoder.CurrentThreshold(),
				Samples:      samples,
			}
			if len(samples) == 0 {
				result.Type = "captureResult"
				result.Error = "Пока нет данных для захвата"
			}
			req.response <- result
		case <-diagnosticTicker.C:
			diagnostic := videoDecoder.TakeDiagnostics()
			samplesPerSecond := diagnostic.Samples - lastDiagnosticSampleCount
			if samplesPerSecond < 0 {
				samplesPerSecond = diagnostic.Samples
			}
			lastDiagnosticSampleCount = diagnostic.Samples
			log.Printf(
				"PAL diag: input=%d samp/s level=%.4f..%.4f threshold=%.4f last=%.4f; pulses=%d H=%d broad=%d eq=%d short<1.5us=%d gap8-18us=%d wide>34us=%d (last=%.2f max=%.2f us); H width=%.2f interval=%.2f us accepted=%d rejected=%d half-intervals=%d locked=%t; broad width=%.2f interval=%.2f us; eq width=%.2f interval=%.2f us half-intervals=%d field events=%d locked=%t",
				samplesPerSecond,
				diagnostic.LowLevel,
				diagnostic.HighLevel,
				diagnostic.Threshold,
				diagnostic.LastValue,
				diagnostic.Pulses,
				diagnostic.LineCandidates,
				diagnostic.BroadCandidates,
				diagnostic.EqualizingCandidates,
				diagnostic.VeryShortPulses,
				diagnostic.GapWidthPulses,
				diagnostic.OverwidePulses,
				diagnostic.LastOtherWidthUs,
				diagnostic.MaxOtherWidthUs,
				diagnostic.LastLineWidthUs,
				diagnostic.LastLineIntervalUs,
				diagnostic.AcceptedLines,
				diagnostic.RejectedLineTimes,
				diagnostic.HalfLineIntervals,
				diagnostic.LineLocked,
				diagnostic.LastBroadWidthUs,
				diagnostic.LastBroadIntervalUs,
				diagnostic.LastEqualizingWidthUs,
				diagnostic.LastEqualizingIntervalUs,
				diagnostic.EqualizingHalfIntervals,
				diagnostic.FieldSyncEvents,
				diagnostic.FieldLocked,
			)
		case req := <-tuneRequests:
			err := setCenterFrequency(dev, req.frequencyHz)
			if err == nil {
				currentFrequencyHz = uint32(req.frequencyHz)
				hub.setFrequency(req.frequencyHz)
				filter.Reset()
				videoDecoder.Reset()
				captureBuffer.Reset()
				batch.Reset()
				settleSamples = int(actualRate) / 10
				drainIQ(iqStream)
				if err := hub.publishSync(videoDecoder.SyncStatus()); err != nil {
					return err
				}
			}
			req.response <- err
		case iq, ok := <-iqStream:
			if !ok {
				if ctx.Err() != nil {
					return nil
				}
				if err := sdr.StreamErr(dev); err != nil {
					return fmt.Errorf("IQ-поток завершился: %w", err)
				}
				return fmt.Errorf("IQ-поток неожиданно завершился")
			}

			if settleSamples > 0 {
				if len(iq) >= settleSamples {
					iq = iq[settleSamples:]
					settleSamples = 0
				} else {
					settleSamples -= len(iq)
					continue
				}
			}

			envelope := make([]float32, len(iq))
			if err := filter.Process(iq, envelope); err != nil {
				return err
			}
			captureBuffer.Add(envelope)
			for _, frame := range videoDecoder.Process(envelope) {
				if err := hub.publishVideoFrame(frame, palWidth, palFrameHeight); err != nil {
					return err
				}
			}
			for _, value := range envelope {
				if batch.Add(value) {
					if err := hub.publishSamples(batch.Values()); err != nil {
						return err
					}
					if err := hub.publishSync(videoDecoder.SyncStatus()); err != nil {
						return err
					}
					batch.Reset()
				}
			}
		}
	}
}

func setCenterFrequency(dev sdr.Device, frequencyHz uint64) error {
	if frequencyHz == 0 || frequencyHz > uint64(^uint32(0)) {
		return fmt.Errorf("частота должна быть в диапазоне 1..%d Hz", ^uint32(0))
	}
	if ranger, ok := dev.(interface{ FreqRange() (uint32, uint32) }); ok {
		minHz, maxHz := ranger.FreqRange()
		if frequencyHz < uint64(minHz) || frequencyHz > uint64(maxHz) {
			return fmt.Errorf("частота вне диапазона тюнера %d..%d Hz", minHz, maxHz)
		}
	}
	return dev.SetCenterFreq(uint32(frequencyHz))
}

func drainIQ(iqStream <-chan []complex64) {
	for {
		select {
		case _, ok := <-iqStream:
			if !ok {
				return
			}
		default:
			return
		}
	}
}

type MovingAverage struct {
	window []float32
	next   int
	count  int
	sum    float64
}

func NewMovingAverage(width int) (*MovingAverage, error) {
	if width < 1 {
		return nil, fmt.Errorf("ширина сглаживающего фильтра должна быть положительной")
	}
	return &MovingAverage{window: make([]float32, width)}, nil
}

func (f *MovingAverage) Reset() {
	for i := range f.window {
		f.window[i] = 0
	}
	f.next = 0
	f.count = 0
	f.sum = 0
}

func (f *MovingAverage) Process(iq []complex64, out []float32) error {
	if len(out) < len(iq) {
		return fmt.Errorf("буфер огибающей короче IQ-блока")
	}

	for i, sample := range iq {
		amp := float32(math.Hypot(float64(real(sample)), float64(imag(sample))))
		if f.count == len(f.window) {
			f.sum -= float64(f.window[f.next])
		} else {
			f.count++
		}
		f.window[f.next] = amp
		f.sum += float64(amp)
		f.next = (f.next + 1) % len(f.window)
		out[i] = float32(f.sum / float64(f.count))
	}
	return nil
}

type envelopeBatch struct {
	points       [][2]float32
	bucketWidth  int
	bucketCount  int
	samplesInBin int
	minimum      float32
	maximum      float32
}

func newEnvelopeBatch(bins, bucketWidth int) *envelopeBatch {
	return &envelopeBatch{
		points:      make([][2]float32, bins),
		bucketWidth: bucketWidth,
	}
}

func (b *envelopeBatch) Add(value float32) bool {
	if b.samplesInBin == 0 {
		b.minimum, b.maximum = value, value
	} else {
		if value < b.minimum {
			b.minimum = value
		}
		if value > b.maximum {
			b.maximum = value
		}
	}
	b.samplesInBin++
	if b.samplesInBin < b.bucketWidth {
		return false
	}

	b.points[b.bucketCount] = [2]float32{b.minimum, b.maximum}
	b.bucketCount++
	b.samplesInBin = 0
	return b.bucketCount == len(b.points)
}

func (b *envelopeBatch) Values() [][2]float32 {
	return b.points
}

func (b *envelopeBatch) Reset() {
	b.bucketCount = 0
	b.samplesInBin = 0
}
