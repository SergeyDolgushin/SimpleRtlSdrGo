package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestWebServerServesPageAndStreamsEnvelope(t *testing.T) {
	hub := newEnvelopeHub(100_000_000, 2_048_000)
	requests := make(chan tuneRequest)
	captureRequests := make(chan captureRequest)
	server, err := startWebServer("127.0.0.1:0", hub, requests, captureRequests)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			t.Errorf("shutdown server: %v", err)
		}
	})

	response, err := http.Get("http://" + server.Address() + "/")
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		t.Fatalf("GET / status = %d, want 200", response.StatusCode)
	}
	response.Body.Close()

	wsURL := url.URL{Scheme: "ws", Host: server.Address(), Path: "/ws"}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))

	var status envelopeMessage
	if err := conn.ReadJSON(&status); err != nil {
		t.Fatal(err)
	}
	if status.Type != "status" || status.FrequencyHz != 100_000_000 || status.SampleRateHz != 2_048_000 {
		t.Fatalf("initial status = %+v", status)
	}

	if err := hub.publishSamples([][2]float32{{0.1, 0.4}}); err != nil {
		t.Fatal(err)
	}
	var frame envelopeMessage
	if err := conn.ReadJSON(&frame); err != nil {
		t.Fatal(err)
	}
	if frame.Type != "envelope" || len(frame.MinMax) != 1 || frame.MinMax[0] != [2]float32{0.1, 0.4} {
		t.Fatalf("envelope frame = %+v", frame)
	}

	if err := hub.publishSync(PALSyncStatus{LineLocked: true, FieldLocked: true}); err != nil {
		t.Fatal(err)
	}
	var sync syncMessage
	if err := conn.ReadJSON(&sync); err != nil {
		t.Fatal(err)
	}
	if sync.Type != "sync" || !sync.LineLocked || !sync.FieldLocked {
		t.Fatalf("sync status = %+v", sync)
	}

	pixels := make([]byte, palWidth*palFrameHeight)
	for i := range pixels {
		pixels[i] = uint8(i)
	}
	if err := hub.publishVideoFrame(pixels, palWidth, palFrameHeight); err != nil {
		t.Fatal(err)
	}
	var video videoMessage
	if err := conn.ReadJSON(&video); err != nil {
		t.Fatal(err)
	}
	if video.Type != "video" || len(video.JPEG) == 0 {
		t.Fatalf("video message is empty: type=%q", video.Type)
	}
	decodedFrame, err := jpeg.Decode(bytes.NewReader(video.JPEG))
	if err != nil {
		t.Fatalf("video payload is not a JPEG: %v", err)
	}
	if got, want := decodedFrame.Bounds().Dx(), 768; got != want {
		t.Fatalf("video frame width = %d, want %d", got, want)
	}
	if got, want := decodedFrame.Bounds().Dy(), 576; got != want {
		t.Fatalf("video frame height = %d, want %d", got, want)
	}
}

func TestWebSocketTuneCommandRequestsRetune(t *testing.T) {
	hub := newEnvelopeHub(100_000_000, 2_048_000)
	requests := make(chan tuneRequest)
	captureRequests := make(chan captureRequest)
	server, err := startWebServer("127.0.0.1:0", hub, requests, captureRequests)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			t.Errorf("shutdown server: %v", err)
		}
	})

	wsURL := url.URL{Scheme: "ws", Host: server.Address(), Path: "/ws"}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))

	var status envelopeMessage
	if err := conn.ReadJSON(&status); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteJSON(webCommand{Type: "tune", FrequencyHz: 101_700_000}); err != nil {
		t.Fatal(err)
	}

	request := <-requests
	if request.frequencyHz != 101_700_000 {
		t.Fatalf("requested frequency = %d, want 101700000", request.frequencyHz)
	}
	hub.setFrequency(request.frequencyHz)
	request.response <- nil

	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	var result tuneResult
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if !result.OK || result.FrequencyHz != 101_700_000 {
		t.Fatalf("tune result = %+v", result)
	}
}

func TestWebSocketCaptureCommandReturnsEnvelopeSnapshot(t *testing.T) {
	hub := newEnvelopeHub(100_000_000, 2_048_000)
	tuneRequests := make(chan tuneRequest)
	captureRequests := make(chan captureRequest)
	server, err := startWebServer("127.0.0.1:0", hub, tuneRequests, captureRequests)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			t.Errorf("shutdown server: %v", err)
		}
	})

	wsURL := url.URL{Scheme: "ws", Host: server.Address(), Path: "/ws"}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))

	var status envelopeMessage
	if err := conn.ReadJSON(&status); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteJSON(webCommand{Type: "capture"}); err != nil {
		t.Fatal(err)
	}

	request := <-captureRequests
	request.response <- captureMessage{
		Type:         "capture",
		SampleRateHz: 2_048_000,
		FrequencyHz:  100_000_000,
		FirstSample:  123,
		Threshold:    0.12,
		Samples:      []float32{0.1, 0.2, 0.3},
	}

	var capture captureMessage
	if err := conn.ReadJSON(&capture); err != nil {
		t.Fatal(err)
	}
	if capture.Type != "capture" || capture.SampleRateHz != 2_048_000 ||
		capture.FirstSample != 123 || capture.Threshold != 0.12 ||
		len(capture.Samples) != 3 || capture.Samples[2] != 0.3 {
		t.Fatalf("capture message = %+v", capture)
	}
}
