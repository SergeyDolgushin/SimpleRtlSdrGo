package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"os/signal"

	"rtlsdr/internal/sdr/rtlsdr/purego"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() (retErr error) {
	freqHz := flag.Uint64("freq-hz", 0, "частота настройки SDR в герцах (обязательный параметр)")
	outPath := flag.String("out", "envelope.f32", "файл огибающей в формате raw float32 little-endian")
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

	// Open предназначен для рабочего открытия с восстановлением при сбоях.
	dev, err := driver.Open(0)
	if err != nil {
		return fmt.Errorf("открытие RTL-SDR: %w", err)
	}
	defer func() {
		if err := dev.Close(); err != nil && retErr == nil {
			retErr = fmt.Errorf("закрытие RTL-SDR: %w", err)
		}
	}()

	// sampleRate := rtl2832u.MaxSampleRateHz
	sampleRate := uint32(2_048_000)
	if err := dev.SetSampleRate(sampleRate); err != nil {
		return fmt.Errorf("настройка частоты дискретизации: %w", err)
	}

	if err := dev.SetCenterFreq(uint32(*freqHz)); err != nil {
		return fmt.Errorf("настройка частоты %d Hz: %w", *freqHz, err)
	}

	// Используем фактическую частоту дискретизации, если драйвер её сообщает.
	if rateReader, ok := dev.(interface {
		ActualSampleRate() (uint32, error)
	}); ok {
		sampleRate, err = rateReader.ActualSampleRate()
		fmt.Printf("настройка частоты дискретизации: %w", sampleRate)
		if err != nil {
			return fmt.Errorf("чтение фактической частоты дискретизации: %w", err)
		}
	}

	file, err := os.Create(*outPath)
	if err != nil {
		return fmt.Errorf("создание файла %q: %w", *outPath, err)
	}
	writer := bufio.NewWriterSize(file, 1<<20)
	defer func() {
		if err := writer.Flush(); err != nil && retErr == nil {
			retErr = fmt.Errorf("запись огибающей: %w", err)
		}
		if err := file.Close(); err != nil && retErr == nil {
			retErr = fmt.Errorf("закрытие файла огибающей: %w", err)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	iqStream, err := dev.StreamIQ(ctx)
	if err != nil {
		return fmt.Errorf("запуск IQ-потока: %w", err)
	}

	filter, err := NewMovingAverage(5)
	if err != nil {
		return err
	}

	fmt.Printf("Приём: %d Hz, %d MS/s; огибающая записывается в %s\n",
		*freqHz, sampleRate/1_000_000, *outPath)

	for {
		select {
		case <-ctx.Done():
			return nil
		case iq, ok := <-iqStream:
			if !ok {
				if ctx.Err() != nil {
					return nil
				}
				return fmt.Errorf("IQ-поток неожиданно завершился")
			}

			envelope := make([]float32, len(iq))
			if err := filter.Process(iq, envelope); err != nil {
				return err
			}

			raw := make([]byte, 4*len(envelope))
			for i, value := range envelope {
				binary.LittleEndian.PutUint32(raw[4*i:], math.Float32bits(value))
			}
			if _, err := writer.Write(raw); err != nil {
				return fmt.Errorf("запись файла огибающей: %w", err)
			}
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

func (f *MovingAverage) Process(iq []complex64, out []float32) error {
	if len(out) < len(iq) {
		return fmt.Errorf("буфер огибающей короче IQ-блока")
	}

	for i, sample := range iq {
		amp := float32(math.Hypot(
			float64(real(sample)),
			float64(imag(sample)),
		))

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
