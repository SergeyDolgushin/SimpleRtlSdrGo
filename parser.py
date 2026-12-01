#!/usr/bin/env python3
"""Парсер бинарного файла огибающей радиосигнала (float32, little-endian).

Формат: сырой бинарный файл, каждый sample — 4 байта IEEE 754 float32 LE.
Сгенерирован Go-программой из SimpleRtlSdr.
"""

import struct
import sys
import argparse
import math
from pathlib import Path


def parse_envelope(filepath: str, *, sample_rate: float | None = None):
    """Парсит бинарный файл огибающей и возвращает список float32 значений."""
    path = Path(filepath)
    if not path.exists():
        raise FileNotFoundError(f"Файл не найден: {filepath}")

    file_size = path.stat().st_size
    if file_size % 4 != 0:
        raise ValueError(
            f"Размер файла {file_size} байт не кратен 4 (размер float32)"
        )

    num_samples = file_size // 4

    # array.array('f') = C float (IEEE 754, 4 байта)
    # fromfile читает напрямую в память — без строки формата, без лимитов
    import array
    arr = array.array('f')
    with open(filepath, "rb") as f:
        arr.fromfile(f, num_samples)

    return arr.tolist()


def print_summary(samples: list[float], sample_rate: float | None = None):
    """Выводит сводную статистику по огибающей."""
    n = len(samples)
    if n == 0:
        print("Файл пуст или не содержит данных")
        return

    min_val = min(samples)
    max_val = max(samples)
    mean_val = sum(samples) / n
    peak_val = max(abs(s) for s in samples)

    # Вычисляем среднеквадратичное
    rms = math.sqrt(sum(s * s for s in samples) / n)

    print("=" * 60)
    print(f"  Статистика огибающей радиосигнала")
    print("=" * 60)
    print(f"  Количество сэмплов:      {n:,}")
    if sample_rate:
        duration = n / sample_rate
        print(f"  Длительность:            {duration:.3f} с")
        print(f"  Частота дискретизации:   {sample_rate / 1e6:.2f} МГц")
    print(f"  Минимальное значение:    {min_val:.6f}")
    print(f"  Максимальное значение:   {max_val:.6f}")
    print(f"  Среднее значение:        {mean_val:.6f}")
    print(f"  Пиковое значение:        {peak_val:.6f}")
    print(f"  RMS:                     {rms:.6f}")
    print("=" * 60)


def print_peak_analysis(samples: list[float], sample_rate: float):
    """Анализ пиков огибающей."""
    threshold = max(samples) * 0.7  # пики > 70% от максимума

    peak_indices = [
        i for i in range(1, len(samples) - 1)
        if samples[i] > threshold and samples[i] > samples[i - 1] and samples[i] > samples[i + 1]
    ]

    print(f"\nПики (>{threshold:.4f}, {len(peak_indices)} шт.):")
    for idx in peak_indices[:20]:  # первые 20
        t = idx / sample_rate if sample_rate else idx
        print(f"  Сэмпл #{idx:>10,}  амплитуда={samples[idx]:.6f}  время={t*1e6:.2f} мкс")
    if len(peak_indices) > 20:
        print(f"  ... и ещё {len(peak_indices) - 20} пиков")


def save_histogram(samples: list[float], bins: int = 100, out_path: str | None = None):
    """Строит гистограмму амплитуд (ASCII или в файл)."""
    min_val = min(samples)
    max_val = max(samples)
    bin_width = (max_val - min_val) / bins if bins > 0 else 1

    histogram = [0] * bins
    for s in samples:
        idx = int((s - min_val) / bin_width)
        if idx >= bins:
            idx = bins - 1
        histogram[idx] += 1

    max_count = max(histogram)
    bar_width = 50

    lines = []
    lines.append(f"\nГистограмма амплитуд ({bins} бинов):")
    lines.append(f"{'Амплитуда':>14s} | {'Количество':>10s} | {'Визуализация'}")
    lines.append("-" * 60)

    step = max(1, len(histogram) // 20)  # показываем ~20 строк
    for i in range(0, len(histogram), step):
        amp = min_val + (i + 0.5) * bin_width
        count = histogram[i]
        bar_len = int(count / max_count * bar_width)
        bar = "█" * bar_len
        lines.append(f"{amp:14.4f} | {count:10,} | {bar}")

    text = "\n".join(lines)
    print(text)

    if out_path:
        Path(out_path).write_text(text, encoding="utf-8")
        print(f"Гистограмма сохранена в {out_path}")


def main():
    parser = argparse.ArgumentParser(
        description="Парсер бинарного файла огибающей (float32 LE)"
    )
    parser.add_argument(
        "file",
        nargs="?",
        default="envelope.f32",
        help="Путь к файлу (по умолчанию: envelope.f32)",
    )
    parser.add_argument(
        "-r", "--sample-rate",
        type=float,
        default=None,
        help="Частота дискретизации в Гц (для расчёта длительности)",
    )
    parser.add_argument(
        "-n", "--num-samples",
        type=int,
        default=0,
        help="Количество сэмплов для вывода (0 = все)",
    )
    parser.add_argument(
        "--histogram",
        type=int,
        default=0,
        help="Показать гистограмму с указанным числом бинов",
    )
    parser.add_argument(
        "--peaks",
        action="store_true",
        help="Показать анализ пиков (требует --sample-rate)",
    )

    args = parser.parse_args()

    try:
        samples = parse_envelope(args.file)
    except (FileNotFoundError, ValueError) as e:
        print(f"Ошибка: {e}", file=sys.stderr)
        sys.exit(1)

    # Вывод первых N сэмплов
    if args.num_samples > 0:
        n = min(args.num_samples, len(samples))
        print(f"Первые {n} сэмплов:")
        for i in range(n):
            print(f"  [{i:>8}] {samples[i]:.10f}")
    else:
        # Показываем первые 10 и последние 10
        print("Первые 10 сэмплов:")
        for i in range(min(10, len(samples))):
            print(f"  [{i:>8}] {samples[i]:.10f}")
        if len(samples) > 20:
            print("Последние 10 сэмплов:")
            for i in range(max(10, len(samples) - 10), len(samples)):
                print(f"  [{i:>8}] {samples[i]:.10f}")

    # Статистика
    print_summary(samples, args.sample_rate)

    # Анализ пиков
    if args.peaks and args.sample_rate:
        print_peak_analysis(samples, args.sample_rate)
    elif args.peaks and not args.sample_rate:
        print("Внимание: для анализа пиков укажите --sample-rate", file=sys.stderr)

    # Гистограмма
    if args.histogram > 0:
        save_histogram(samples, args.histogram)


if __name__ == "__main__":
    main()