package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestWebServerServesPageAndStreamsEnvelope(t *testing.T) {
	hub := newEnvelopeHub(100_000_000, 2_048_000)
	requests := make(chan tuneRequest)
	server, err := startWebServer("127.0.0.1:0", hub, requests)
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
}

func TestWebSocketTuneCommandRequestsRetune(t *testing.T) {
	hub := newEnvelopeHub(100_000_000, 2_048_000)
	requests := make(chan tuneRequest)
	server, err := startWebServer("127.0.0.1:0", hub, requests)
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
