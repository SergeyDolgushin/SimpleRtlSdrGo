#!/usr/bin/env python3
"""Парсер бинарного файла огибающей радиосигнала (float32, little-endian).

Формат: сырой бинарный файл, каждый sample — 4 байта IEEE 754 float32 LE.
Сгенерирован Go-программой из SimpleRtlSdr.

Usage:
    python parser.py envelope.f32                          # статистика
    python parser.py envelope.f32 --sample-rate 2400000    # + длительность
    python parser.py envelope.f32 --plot                   # график в окне
    python parser.py envelope.f32 --plot -t 2 -d 5         # 5 сек начиная с 2 сек
    python parser.py envelope.f32 --plot --zoom 1000       # показать 1000 сэмплов
    python parser.py envelope.f32 --plot -d 0.1 --no-dec   # 0.1 сек без даунсемплинга
"""

import struct
import sys
import argparse
import math
import array
from pathlib import Path


def parse_envelope(filepath: str):
    """Парсит бинарный файл огибающей и возвращает array.array('f')."""
    path = Path(filepath)
    if not path.exists():
        raise FileNotFoundError(f"Файл не найден: {filepath}")

    file_size = path.stat().st_size
    if file_size % 4 != 0:
        raise ValueError(
            f"Размер файла {file_size} байт не кратен 4 (размер float32)"
        )

    num_samples = file_size // 4

    arr = array.array('f')
    with open(filepath, "rb") as f:
        arr.fromfile(f, num_samples)

    return arr


def load_segment(samples: array.array, start_sec: float, duration_sec: float,
                 sample_rate: float) -> tuple[list[float], list[float]]:
    """Загружает сегмент сигнала и возвращает (time_axis, amplitude)."""
    if sample_rate <= 0:
        print("Ошибка: для --plot требуется --sample-rate", file=sys.stderr)
        sys.exit(1)

    start_idx = int(start_sec * sample_rate)
    num_points = int(duration_sec * sample_rate)

    if start_idx >= len(samples):
        print(f"Ошибка: время начала {start_sec}с выходит за пределы файла "
              f"(длительность {len(samples)/sample_rate:.1f}с)", file=sys.stderr)
        sys.exit(1)

    end_idx = min(start_idx + num_points, len(samples))
    amplitude = samples[start_idx:end_idx].tolist()
    time_axis = [i / sample_rate for i in range(len(amplitude))]

    return time_axis, amplitude


def plot_envelope(samples: array.array, sample_rate: float,
                  start_sec: float, duration_sec: float, zoom: int | None = None,
                  no_decimate: bool = False):
    """Строит график огибающей в отдельном окне."""
    try:
        import matplotlib
        matplotlib.use('TkAgg')
        import matplotlib.pyplot as plt
    except ImportError:
        print("matplotlib не установлен. Установите:", file=sys.stderr)
        print("  pip install matplotlib", file=sys.stderr)
        sys.exit(1)

    # --- Загружаем данные ---
    if zoom:
        end_idx = min(zoom, len(samples))
        amplitude = samples[:end_idx].tolist()
        if sample_rate:
            time_axis = [i / sample_rate for i in range(len(amplitude))]
            x_label = f"Время (с), шаг = {1/sample_rate*1e6:.2f} мкс"
        else:
            time_axis = list(range(len(amplitude)))
            x_label = "Номер сэмпла"
    else:
        time_axis, amplitude = load_segment(samples, start_sec, duration_sec, sample_rate)
        x_label = f"Время (с), начало = {start_sec:.1f}с, длительность = {duration_sec:.1f}с"

    if not amplitude:
        print("Нет данных для отображения", file=sys.stderr)
        sys.exit(1)

    # --- ДАУНСЕМПЛИНГ: если точек > 10000 и не отключено ---
    max_plot_points = 10000
    n = len(amplitude)
    if n > max_plot_points and not no_decimate:
        step = n / max_plot_points
        amplitude = [amplitude[int(i * step)] for i in range(max_plot_points)]
        if sample_rate:
            time_axis = [i / sample_rate for i in range(max_plot_points)]
        else:
            time_axis = list(range(max_plot_points))
        print(f"Сэмплинг: {n:,} -> {len(amplitude):,} точек для отображения")
    elif n > max_plot_points and no_decimate:
        print(f"ВНИМАНИЕ: {n:,} точек без даунсемплинга — график может тормозить")

    fig, ax = plt.subplots(figsize=(14, 5))

    # Линия без fill_between
    ax.plot(time_axis, amplitude, linewidth=0.8, color='#1a73e8', alpha=0.8)

    # Статистика на графике
    min_v = min(amplitude)
    max_v = max(amplitude)
    mean_v = sum(amplitude) / len(amplitude)
    rms = math.sqrt(sum(s * s for s in amplitude) / len(amplitude))

    stats_text = (
        f"min={min_v:.4f}  max={max_v:.4f}  mean={mean_v:.4f}  RMS={rms:.4f}\n"
        f"сэмплов={len(amplitude):,}"
    )
    ax.text(0.02, 0.95, stats_text, transform=ax.transAxes,
            fontsize=9, verticalalignment='top',
            bbox=dict(boxstyle='round', facecolor='wheat', alpha=0.5))

    ax.set_xlabel(x_label, fontsize=11)
    ax.set_ylabel("Амплитуда огибающей", fontsize=11)
    ax.set_title("Огибающая радиосигнала", fontsize=13)
    ax.grid(True, alpha=0.3)
    ax.ticklabel_format(style='sci', scilimits=(0, 0), axis='x')

    plt.tight_layout()
    plt.show()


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
    threshold = max(samples) * 0.7

    peak_indices = [
        i for i in range(1, len(samples) - 1)
        if samples[i] > threshold and samples[i] > samples[i - 1] and samples[i] > samples[i + 1]
    ]

    print(f"\nПики (>{threshold:.4f}, {len(peak_indices)} шт.):")
    for idx in peak_indices[:20]:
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

    step = max(1, len(histogram) // 20)
    for i in range(0, len(histogram), step):
        amp = min_val + (i + 0.5) * bin_width
        count = histogram[i]
        bar_len = int(count / max_count * bar_width)
        bar = "\u2588" * bar_len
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

    parser.add_argument(
        "--plot",
        action="store_true",
        help="Открыть график огибающей в отдельном окне",
    )
    parser.add_argument(
        "-t", "--start",
        type=float,
        default=0.0,
        help="Время начала сегмента для графика (сек)",
    )
    parser.add_argument(
        "-d", "--duration",
        type=float,
        default=5.0,
        help="Длительность сегмента для графика (сек, по умолчанию 5)",
    )
    parser.add_argument(
        "--zoom",
        type=int,
        default=0,
        help="Zoom-режим: показать N сэмплов из начала (игнорирует -t/-d)",
    )
    parser.add_argument(
        "--no-dec", "--no-decimate",
        action="store_true",
        default=False,
        help="Отключить даунсемплинг — выводить все точки (для коротких сегментов)",
    )

    args = parser.parse_args()

    try:
        samples = parse_envelope(args.file)
    except (FileNotFoundError, ValueError) as e:
        print(f"Ошибка: {e}", file=sys.stderr)
        sys.exit(1)

    if args.plot:
        if args.sample_rate is None and not args.zoom:
            print("Внимание: для --plot рекомендуется указать --sample-rate",
                  file=sys.stderr)
        plot_envelope(samples, args.sample_rate, args.start, args.duration,
                      args.zoom if args.zoom else None,
                      no_decimate=args.no_dec)
        return

    samples_list = samples.tolist()

    if args.num_samples > 0:
        n = min(args.num_samples, len(samples_list))
        print(f"Первые {n} сэмплов:")
        for i in range(n):
            print(f"  [{i:>8}] {samples_list[i]:.10f}")
    else:
        print("Первые 10 сэмплов:")
        for i in range(min(10, len(samples_list))):
            print(f"  [{i:>8}] {samples_list[i]:.10f}")
        if len(samples_list) > 20:
            print("Последние 10 сэмплов:")
            for i in range(max(10, len(samples_list) - 10), len(samples_list)):
                print(f"  [{i:>8}] {samples_list[i]:.10f}")

    print_summary(samples_list, args.sample_rate)

    if args.peaks and args.sample_rate:
        print_peak_analysis(samples_list, args.sample_rate)
    elif args.peaks and not args.sample_rate:
        print("Внимание: для анализа пиков укажите --sample-rate", file=sys.stderr)

    if args.histogram > 0:
        save_histogram(samples_list, args.histogram)


if __name__ == "__main__":
    main()