package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const pageHTML = `<!doctype html>
<html lang="ru">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>RTL-SDR — огибающая</title>
  <style>
    :root { color-scheme: dark; font: 16px system-ui, sans-serif; background: #10151c; color: #e6edf3; }
    body { max-width: 1100px; margin: 32px auto; padding: 0 18px; }
    h1 { font-size: 1.4rem; margin-bottom: 20px; }
    form { display: flex; flex-wrap: wrap; align-items: end; gap: 10px; margin-bottom: 12px; }
    label { display: grid; gap: 5px; color: #9daab8; font-size: .9rem; }
    input, button { box-sizing: border-box; min-height: 40px; border: 1px solid #394655; border-radius: 6px; background: #18212b; color: #e6edf3; padding: 8px 11px; font: inherit; }
    input { width: 190px; }
    #capture-offset { width: min(100%, 500px); }
    button { cursor: pointer; background: #1769aa; border-color: #247fc5; }
    button:disabled { opacity: .55; cursor: wait; }
    #status { min-height: 1.5em; color: #9daab8; font-size: .9rem; }
    canvas { display: block; width: 100%; height: min(60vh, 500px); min-height: 260px; background: #0b1016; border: 1px solid #293541; border-radius: 8px; }
    #capture-chart { height: min(45vh, 360px); min-height: 220px; }
    #video { display: block; width: min(100%, 384px); height: auto; margin: 18px auto; background: #080b0f; border: 1px solid #293541; image-rendering: pixelated; }
    .hint { color: #8190a0; font-size: .85rem; }
  </style>
</head>
<body>
  <h1>RTL-SDR — огибающая видеосигнала</h1>
  <form id="tune-form">
    <label>Центральная частота, MHz
      <input id="frequency" type="number" min="0.001" max="4294.967295" step="0.001" required>
    </label>
    <button id="tune" type="submit">Настроить</button>
  </form>
  <div id="status">Подключение…</div>
  <canvas id="chart" aria-label="График амплитуды огибающей"></canvas>
  <section>
    <h2>Детальный захват огибающей</h2>
    <button id="capture-button" type="button">Захватить последние 80 мс</button>
    <button id="download-capture" type="button" disabled>Скачать захват для анализа</button>
    <p id="capture-status" class="hint">Захват содержит сглаженную огибающую, которую получает PAL-декодер.</p>
    <label>Начало отображаемого участка, мс
      <input id="capture-offset" type="range" min="0" max="19" step="1" value="0" disabled>
    </label>
    <canvas id="capture-chart" aria-label="Детальный график огибающей и порога синхронизации"></canvas>
      <p class="hint">Полный захват охватывает 80 мс — достаточно для нескольких полей PAL и анализа границ кадра. Перемещайте ползунок; на графике отображается участок шириной до 1 мс. Для анализа скачайте JSON и прикрепите его к сообщению.</p>
  </section>
  <h2>PAL, чёрно-белое изображение</h2>
  <img id="video" alt="Изображение PAL появится после обнаружения строчной и кадровой синхронизации">
  <p class="hint">График показывает минимум и максимум огибающей в каждом временном интервале. Обновление 20 раз в секунду.</p>
<script>
(() => {
  const canvas = document.getElementById('chart');
  const ctx = canvas.getContext('2d');
  const captureCanvas = document.getElementById('capture-chart');
  const captureCtx = captureCanvas.getContext('2d');
  const captureButton = document.getElementById('capture-button');
  const downloadCaptureButton = document.getElementById('download-capture');
  const captureOffset = document.getElementById('capture-offset');
  const captureStatus = document.getElementById('capture-status');
  const video = document.getElementById('video');
  const status = document.getElementById('status');
  const input = document.getElementById('frequency');
  const button = document.getElementById('tune');
  const form = document.getElementById('tune-form');
  let socket;
  let latestCapture;

  function draw(points) {
    const scale = window.devicePixelRatio || 1;
    const width = Math.max(1, Math.floor(canvas.clientWidth * scale));
    const height = Math.max(1, Math.floor(canvas.clientHeight * scale));
    if (canvas.width !== width || canvas.height !== height) {
      canvas.width = width;
      canvas.height = height;
    }

    ctx.clearRect(0, 0, width, height);
    ctx.strokeStyle = '#24313d';
    ctx.lineWidth = scale;
    for (let i = 1; i < 5; i++) {
      const y = height * i / 5;
      ctx.beginPath();
      ctx.moveTo(0, y);
      ctx.lineTo(width, y);
      ctx.stroke();
    }
    if (!points || !points.length) return;

    let low = Infinity;
    let high = -Infinity;
    for (const point of points) {
      low = Math.min(low, point[0]);
      high = Math.max(high, point[1]);
    }
    if (!(high > low)) {
      high = low + 1e-6;
    }
    const padding = (high - low) * 0.08;
    low -= padding;
    high += padding;
    const yOf = value => height - (value - low) * height / (high - low);

    ctx.strokeStyle = '#48d597';
    ctx.lineWidth = Math.max(1, scale);
    ctx.beginPath();
    for (let i = 0; i < points.length; i++) {
      const x = i * width / points.length;
      ctx.moveTo(x, yOf(points[i][0]));
      ctx.lineTo(x, yOf(points[i][1]));
    }
    ctx.stroke();
    ctx.fillStyle = '#9daab8';
    ctx.font = (12 * scale) + 'px system-ui, sans-serif';
    ctx.fillText(high.toFixed(3), 8 * scale, 16 * scale);
    ctx.fillText(low.toFixed(3), 8 * scale, height - 8 * scale);
  }

  function drawCapture() {
    const scale = window.devicePixelRatio || 1;
    const width = Math.max(1, Math.floor(captureCanvas.clientWidth * scale));
    const height = Math.max(1, Math.floor(captureCanvas.clientHeight * scale));
    if (captureCanvas.width !== width || captureCanvas.height !== height) {
      captureCanvas.width = width;
      captureCanvas.height = height;
    }

    captureCtx.clearRect(0, 0, width, height);
    captureCtx.strokeStyle = '#24313d';
    captureCtx.lineWidth = scale;
    for (let i = 1; i < 5; i++) {
      const y = height * i / 5;
      captureCtx.beginPath();
      captureCtx.moveTo(0, y);
      captureCtx.lineTo(width, y);
      captureCtx.stroke();
    }
    if (!latestCapture || !latestCapture.samples.length) return;

    const samples = latestCapture.samples;
    const sampleRate = latestCapture.sampleRateHz;
    const start = Math.min(samples.length - 1, Math.round(Number(captureOffset.value) * sampleRate / 1000));
    const windowLength = Math.max(1, Math.round(sampleRate / 1000));
    const end = Math.min(samples.length, start + windowLength);
    let low = Infinity;
    let high = -Infinity;
    for (let i = start; i < end; i++) {
      low = Math.min(low, samples[i]);
      high = Math.max(high, samples[i]);
    }
    if (Number.isFinite(latestCapture.threshold)) {
      low = Math.min(low, latestCapture.threshold);
      high = Math.max(high, latestCapture.threshold);
    }
    if (!(high > low)) high = low + 1e-6;
    const padding = (high - low) * 0.08;
    low -= padding;
    high += padding;
    const yOf = value => height - (value - low) * height / (high - low);

    captureCtx.strokeStyle = '#48d597';
    captureCtx.lineWidth = Math.max(1, scale);
    captureCtx.beginPath();
    for (let i = start; i < end; i++) {
      const x = (i - start) * width / Math.max(1, end - start - 1);
      const y = yOf(samples[i]);
      if (i === start) captureCtx.moveTo(x, y);
      else captureCtx.lineTo(x, y);
    }
    captureCtx.stroke();

    const threshold = latestCapture.threshold;
    if (Number.isFinite(threshold)) {
      const y = yOf(threshold);
      captureCtx.strokeStyle = '#ffbd4a';
      captureCtx.setLineDash([6 * scale, 4 * scale]);
      captureCtx.beginPath();
      captureCtx.moveTo(0, y);
      captureCtx.lineTo(width, y);
      captureCtx.stroke();
      captureCtx.setLineDash([]);
    }

    captureCtx.fillStyle = '#9daab8';
    captureCtx.font = (12 * scale) + 'px system-ui, sans-serif';
    captureCtx.fillText(high.toFixed(3), 8 * scale, 16 * scale);
    captureCtx.fillText(low.toFixed(3), 8 * scale, height - 8 * scale);
    captureCtx.fillText('Порог ' + threshold.toFixed(3), 90 * scale, 16 * scale);
    const firstSample = latestCapture.firstSample + start;
    const endSample = latestCapture.firstSample + end - 1;
    const startMs = start * 1000 / sampleRate;
    const endMs = end * 1000 / sampleRate;
    captureStatus.textContent = 'Захват: ' + (samples.length * 1000 / sampleRate).toFixed(2) +
      ' мс · отображается ' + startMs.toFixed(2) + '–' + endMs.toFixed(2) +
      ' мс · отсчёты ' + firstSample + '–' + endSample +
      ' · частота ' + (latestCapture.frequencyHz / 1e6).toFixed(3) + ' MHz';
  }

  function showCapture(message) {
    captureButton.disabled = false;
    latestCapture = message;
    downloadCaptureButton.disabled = !message.samples.length;
    const durationMs = message.samples.length * 1000 / message.sampleRateHz;
    captureOffset.max = String(Math.max(0, Math.floor(durationMs - 1)));
    captureOffset.value = '0';
    captureOffset.disabled = Number(captureOffset.max) === 0;
    drawCapture();
  }

  function downloadCapture() {
    if (!latestCapture || !latestCapture.samples.length) return;
    const blob = new Blob([JSON.stringify(latestCapture)], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    const timestamp = new Date().toISOString().replace(/[:.]/g, '-');
    link.href = url;
    link.download = 'rtl-sdr-capture-' + latestCapture.frequencyHz + 'Hz-' + timestamp + '.json';
    document.body.appendChild(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  function connect() {
    const scheme = location.protocol === 'https:' ? 'wss:' : 'ws:';
    socket = new WebSocket(scheme + '//' + location.host + '/ws');
    socket.onopen = () => { status.textContent = 'Подключено'; };
    socket.onclose = () => {
      captureButton.disabled = false;
      status.textContent = 'Соединение потеряно; повторное подключение…';
      window.setTimeout(connect, 1000);
    };
    socket.onerror = () => { status.textContent = 'Ошибка WebSocket'; };
    socket.onmessage = event => {
      const message = JSON.parse(event.data);
      if (message.type === 'status') {
        input.value = (message.frequencyHz / 1e6).toFixed(3);
        status.textContent = 'Подключено · ' + message.sampleRateHz.toLocaleString('ru-RU') + ' отсчётов/с';
      } else if (message.type === 'envelope') {
        draw(message.minMax);
      } else if (message.type === 'video') {
        video.src = 'data:image/jpeg;base64,' + message.jpeg;
      } else if (message.type === 'capture') {
        showCapture(message);
      } else if (message.type === 'captureResult') {
        captureButton.disabled = false;
        captureStatus.textContent = message.error;
      } else if (message.type === 'sync') {
        status.textContent = 'Строки: ' + (message.lineLocked ? 'синхронизированы' : 'поиск') +
          ' · Поля: ' + (message.fieldLocked ? 'обнаружены' : 'поиск');
      } else if (message.type === 'tuneResult') {
        button.disabled = false;
        status.textContent = message.ok
          ? 'Настроено: ' + (message.frequencyHz / 1e6).toFixed(3) + ' MHz'
          : 'Не удалось настроить: ' + message.error;
      }
    };
  }

  form.addEventListener('submit', event => {
    event.preventDefault();
    if (!socket || socket.readyState !== WebSocket.OPEN) {
      status.textContent = 'WebSocket не подключён';
      return;
    }
    const mhz = Number(input.value);
    const frequencyHz = Math.round(mhz * 1e6);
    if (!Number.isFinite(mhz) || frequencyHz < 1 || frequencyHz > 0xffffffff) {
      status.textContent = 'Введите частоту в допустимом диапазоне';
      return;
    }
    button.disabled = true;
    status.textContent = 'Перенастройка приёмника…';
    socket.send(JSON.stringify({ type: 'tune', frequencyHz }));
  });

  captureButton.addEventListener('click', () => {
    if (!socket || socket.readyState !== WebSocket.OPEN) {
      captureStatus.textContent = 'WebSocket не подключён';
      return;
    }
    captureButton.disabled = true;
    captureStatus.textContent = 'Получение снимка…';
    socket.send(JSON.stringify({ type: 'capture' }));
  });
  captureOffset.addEventListener('input', drawCapture);
  downloadCaptureButton.addEventListener('click', downloadCapture);

  window.addEventListener('resize', () => { draw(null); drawCapture(); });
  connect();
})();
</script>
</body>
</html>`

type envelopeMessage struct {
	Type         string       `json:"type"`
	FrequencyHz  uint32       `json:"frequencyHz"`
	SampleRateHz uint32       `json:"sampleRateHz"`
	MinMax       [][2]float32 `json:"minMax,omitempty"`
}

type videoMessage struct {
	Type string `json:"type"`
	JPEG []byte `json:"jpeg"`
}

type syncMessage struct {
	Type        string `json:"type"`
	LineLocked  bool   `json:"lineLocked"`
	FieldLocked bool   `json:"fieldLocked"`
}

type tuneRequest struct {
	frequencyHz uint64
	response    chan error
}

type captureRequest struct {
	response chan captureMessage
}

type captureMessage struct {
	Type         string    `json:"type"`
	SampleRateHz uint32    `json:"sampleRateHz"`
	FrequencyHz  uint32    `json:"frequencyHz"`
	FirstSample  int64     `json:"firstSample"`
	Threshold    float64   `json:"threshold"`
	Samples      []float32 `json:"samples"`
	Error        string    `json:"error,omitempty"`
}

type webCommand struct {
	Type        string `json:"type"`
	FrequencyHz uint64 `json:"frequencyHz"`
}

type tuneResult struct {
	Type        string `json:"type"`
	OK          bool   `json:"ok"`
	FrequencyHz uint64 `json:"frequencyHz,omitempty"`
	Error       string `json:"error,omitempty"`
}

type wsClient struct {
	conn *websocket.Conn
	send chan []byte
}

type envelopeHub struct {
	mu           sync.Mutex
	frequencyHz  uint32
	sampleRateHz uint32
	latest       []byte
	latestVideo  []byte
	latestSync   []byte
	clients      map[*wsClient]struct{}
}

func newEnvelopeHub(frequencyHz, sampleRateHz uint32) *envelopeHub {
	return &envelopeHub{
		frequencyHz:  frequencyHz,
		sampleRateHz: sampleRateHz,
		clients:      make(map[*wsClient]struct{}),
	}
}

func (h *envelopeHub) setFrequency(frequencyHz uint64) {
	h.mu.Lock()
	h.frequencyHz = uint32(frequencyHz)
	h.latest = nil
	h.latestVideo = nil
	h.latestSync = nil
	h.mu.Unlock()
}

func (h *envelopeHub) publishSamples(points [][2]float32) error {
	h.mu.Lock()
	message, err := json.Marshal(envelopeMessage{
		Type:         "envelope",
		FrequencyHz:  h.frequencyHz,
		SampleRateHz: h.sampleRateHz,
		MinMax:       points,
	})
	if err != nil {
		h.mu.Unlock()
		return fmt.Errorf("кодирование данных графика: %w", err)
	}
	h.latest = message
	h.broadcastLocked(message)
	h.mu.Unlock()
	return nil
}

func (h *envelopeHub) publishVideoFrame(pixels []byte, width, height int) error {
	if width <= 0 || height <= 0 || len(pixels) != width*height {
		return fmt.Errorf("неверный размер кадра %dx%d: получено %d пикселей", width, height, len(pixels))
	}
	img := &image.Gray{
		Pix:    pixels,
		Stride: width,
		Rect:   image.Rect(0, 0, width, height),
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, img, &jpeg.Options{Quality: 70}); err != nil {
		return fmt.Errorf("кодирование PAL-кадра: %w", err)
	}

	h.mu.Lock()
	message, err := json.Marshal(videoMessage{Type: "video", JPEG: encoded.Bytes()})
	if err != nil {
		h.mu.Unlock()
		return fmt.Errorf("подготовка PAL-кадра: %w", err)
	}
	h.latestVideo = message
	h.broadcastLocked(message)
	h.mu.Unlock()
	return nil
}

func (h *envelopeHub) publishSync(status PALSyncStatus) error {
	message, err := json.Marshal(syncMessage{
		Type:        "sync",
		LineLocked:  status.LineLocked,
		FieldLocked: status.FieldLocked,
	})
	if err != nil {
		return fmt.Errorf("кодирование статуса синхронизации: %w", err)
	}
	h.mu.Lock()
	h.latestSync = message
	h.broadcastLocked(message)
	h.mu.Unlock()
	return nil
}

func (h *envelopeHub) broadcastLocked(message []byte) {
	for client := range h.clients {
		select {
		case client.send <- message:
		default:
			select {
			case <-client.send:
			default:
			}
			select {
			case client.send <- message:
			default:
			}
		}
	}
}

func (h *envelopeHub) addClient(client *wsClient) {
	h.mu.Lock()
	h.clients[client] = struct{}{}
	status, _ := json.Marshal(envelopeMessage{
		Type:         "status",
		FrequencyHz:  h.frequencyHz,
		SampleRateHz: h.sampleRateHz,
	})
	client.send <- status
	if h.latest != nil {
		client.send <- h.latest
	}
	if h.latestSync != nil {
		client.send <- h.latestSync
	}
	if h.latestVideo != nil {
		client.send <- h.latestVideo
	}
	h.mu.Unlock()
}

func (h *envelopeHub) removeClient(client *wsClient) {
	h.mu.Lock()
	delete(h.clients, client)
	h.mu.Unlock()
}

func (h *envelopeHub) closeClients() {
	h.mu.Lock()
	clients := make([]*wsClient, 0, len(h.clients))
	for client := range h.clients {
		clients = append(clients, client)
	}
	h.mu.Unlock()
	for _, client := range clients {
		_ = client.conn.Close()
	}
}

type webServer struct {
	server *http.Server
	hub    *envelopeHub
	addr   string
	Errors chan error
}

func (s *webServer) Shutdown(ctx context.Context) error {
	err := s.server.Shutdown(ctx)
	s.hub.closeClients()
	return err
}

func (s *webServer) Address() string {
	return s.addr
}

func startWebServer(address string, hub *envelopeHub, requests chan<- tuneRequest, captureRequests chan<- captureRequest) (*webServer, error) {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, fmt.Errorf("запуск веб-сервера на %s: %w", address, err)
	}

	upgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool {
			origin := r.Header.Get("Origin")
			if origin == "" {
				return true
			}
			parsed, err := url.Parse(origin)
			return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host == r.Host
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(pageHTML))
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		client := &wsClient{conn: conn, send: make(chan []byte, 4)}
		hub.addClient(client)
		defer func() {
			hub.removeClient(client)
			_ = conn.Close()
		}()

		writerDone := make(chan struct{})
		go writePump(client, writerDone)
		readPump(r.Context(), client, hub, requests, captureRequests)
		_ = conn.Close()
		<-writerDone
	})

	srv := &webServer{
		hub:  hub,
		addr: listener.Addr().String(),
		server: &http.Server{
			Handler:           mux,
			ReadHeaderTimeout: 5 * time.Second,
		},
		Errors: make(chan error, 1),
	}
	go func() {
		if err := srv.server.Serve(listener); err != nil && err != http.ErrServerClosed {
			srv.Errors <- err
		}
	}()
	return srv, nil
}

func readPump(ctx context.Context, client *wsClient, hub *envelopeHub, requests chan<- tuneRequest, captureRequests chan<- captureRequest) {
	conn := client.conn
	conn.SetReadLimit(1024)
	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	})

	for {
		messageType, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if messageType != websocket.TextMessage {
			continue
		}
		var command webCommand
		if err := json.Unmarshal(data, &command); err != nil {
			sendTuneResult(client, tuneResult{Type: "tuneResult", Error: "неверная команда"})
			continue
		}
		if command.Type == "capture" {
			requestCapture(ctx, client, captureRequests)
			continue
		}
		if command.Type != "tune" {
			sendTuneResult(client, tuneResult{Type: "tuneResult", Error: "неверная команда"})
			continue
		}

		response := make(chan error, 1)
		request := tuneRequest{frequencyHz: command.FrequencyHz, response: response}
		select {
		case requests <- request:
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
			sendTuneResult(client, tuneResult{Type: "tuneResult", Error: "приёмник не ответил"})
			continue
		}

		select {
		case err := <-response:
			if err != nil {
				sendTuneResult(client, tuneResult{Type: "tuneResult", Error: err.Error()})
				continue
			}
			hub.mu.Lock()
			frequency := hub.frequencyHz
			hub.mu.Unlock()
			sendTuneResult(client, tuneResult{
				Type:        "tuneResult",
				OK:          true,
				FrequencyHz: uint64(frequency),
			})
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
			sendTuneResult(client, tuneResult{Type: "tuneResult", Error: "перенастройка не завершилась"})
		}
	}
}

func requestCapture(ctx context.Context, client *wsClient, requests chan<- captureRequest) {
	response := make(chan captureMessage, 1)
	request := captureRequest{response: response}
	select {
	case requests <- request:
	case <-ctx.Done():
		return
	case <-time.After(5 * time.Second):
		sendCaptureMessage(ctx, client, captureMessage{Type: "captureResult", Error: "приёмник не ответил на запрос захвата"})
		return
	}

	select {
	case message := <-response:
		sendCaptureMessage(ctx, client, message)
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		sendCaptureMessage(ctx, client, captureMessage{Type: "captureResult", Error: "захват не завершился"})
	}
}

func sendCaptureMessage(ctx context.Context, client *wsClient, message captureMessage) {
	data, err := json.Marshal(message)
	if err != nil {
		data, err = json.Marshal(captureMessage{Type: "captureResult", Error: "ошибка кодирования захвата"})
		if err != nil {
			return
		}
	}
	select {
	case client.send <- data:
	case <-ctx.Done():
	}
}

func sendTuneResult(client *wsClient, result tuneResult) {
	data, err := json.Marshal(result)
	if err != nil {
		return
	}
	select {
	case client.send <- data:
	default:
	}
}

func writePump(client *wsClient, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case message := <-client.send:
			_ = client.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := client.conn.WriteMessage(websocket.TextMessage, message); err != nil {
				return
			}
		case <-ticker.C:
			_ = client.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := client.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
