package main

import (
	"fmt"
	"log"
	"rtlsdr/internal/sdr/rtlsdr/purego"
)

func main() {
	// 1. Создаем экземпляр драйвера
	driver := &purego.Driver{}

	// 2. Перечисляем доступные устройства
	devices, err := driver.Enumerate()
	if err != nil {
		log.Fatalf("Ошибка поиска устройств: %v", err)
	}
	if len(devices) == 0 {
		log.Fatal("Устройства RTL-SDR не найдены")
	}

	fmt.Printf("Найдено устройств: %d\n", len(devices))
	for i, d := range devices {
		fmt.Printf("  [%d] Serial: %s, Product: %s\n", i, d.Serial, d.Product)
	}

	// 3. Открываем первое устройство по индексу
	dev, err := driver.OpenProbe(0)
	if err != nil {
		log.Fatalf("Не удалось открыть устройство: %v", err)
	}
	defer dev.Close() // Важно закрыть устройство после работы

	fmt.Println("Устройство успешно открыто!")

	// 4. Теперь можно настраивать параметры, например, частоту
	// err = dev.SetCenterFreq(100_000_000) // 100 МГц
	// ...

}
