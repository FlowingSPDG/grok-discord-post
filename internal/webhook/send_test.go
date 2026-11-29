package webhook

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSendSuccess(t *testing.T) {
	const token = "superSecretToken_1"
	var gotBody []byte
	var gotQuery, gotType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		gotType = r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		gotBody = b
		if r.Method != http.MethodPost {
			t.Errorf("method %s", r.Method)
		}
		if !strings.Contains(r.URL.Path, "/webhooks/99/"+token) {
			t.Errorf("path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"id":"123456789012345678","channel_id":"42"}`)
	}))
	defer srv.Close()

	msg := mustParse(t, `{"content":"hi"}`)
	if err := Prepare(msg); err != nil {
		t.Fatal(err)
	}
	id, err := testSender(srv).Send(context.Background(), "https://discord.com/api/webhooks/99/"+token+"?thread_id=55", *msg)
	if err != nil {
		t.Fatal(err)
	}
	if id != "123456789012345678" {
		t.Fatalf("id %s", id)
	}
	if !strings.Contains(gotQuery, "wait=true") || !strings.Contains(gotQuery, "thread_id=55") {
		t.Fatalf("query %q", gotQuery)
	}
	if gotType != "application/json" {
		t.Fatalf("content-type %s", gotType)
	}
	if !strings.Contains(string(gotBody), `"content":"hi"`) || !strings.Contains(string(gotBody), `"parse":[]`) {
		t.Fatalf("body %s", gotBody)
	}
	if strings.Contains(string(gotBody), token) {
		t.Fatalf("body contains token: %s", gotBody)
	}
}

func TestSend429ThenSuccess(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"message":"You are being rate limited.","retry_after":0.25,"global":false}`)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"id":"7"}`)
	}))
	defer srv.Close()

	id, err := testSender(srv).Send(context.Background(), discordURL("tok_12345678"), mustContent(t, "hi"))
	if err != nil {
		t.Fatal(err)
	}
	if id != "7" || n != 2 {
		t.Fatalf("id %s requests %d", id, n)
	}
}

func TestSend429Exhausted(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"message":"You are being rate limited.","retry_after":1,"global":false}`)
	}))
	defer srv.Close()

	sender := testSender(srv)
	sender.Max429Retries = 3
	_, err := sender.Send(context.Background(), discordURL("tok_12345678"), mustContent(t, "hi"))
	if !errors.Is(err, ErrTransport) || !strings.Contains(err.Error(), "429") {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("requests %d", n)
	}
}

func TestSend4xx(t *testing.T) {
	const token = "superSecretToken_1"
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"message":"bad token `+token+`","code":50035}`)
	}))
	defer srv.Close()

	_, err := testSender(srv).Send(context.Background(), discordURL(token), mustContent(t, "hi"))
	if !errors.Is(err, ErrRejected) || errors.Is(err, ErrTransport) {
		t.Fatal(err)
	}
	if !strings.Contains(err.Error(), "50035") || strings.Contains(err.Error(), token) {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("requests %d", n)
	}
}

func TestSend5xx(t *testing.T) {
	t.Run("then success", func(t *testing.T) {
		n := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n++
			if n == 1 {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"id":"9"}`)
		}))
		defer srv.Close()
		var slept []time.Duration
		sender := testSender(srv)
		sender.Sleep = func(d time.Duration) { slept = append(slept, d) }
		sender.Backoff = func(retry int) time.Duration { return time.Duration(retry) * time.Millisecond }
		id, err := sender.Send(context.Background(), discordURL("tok_12345678"), mustContent(t, "hi"))
		if err != nil {
			t.Fatal(err)
		}
		if id != "9" || n != 2 || len(slept) != 1 || slept[0] != time.Millisecond {
			t.Fatalf("id %s requests %d slept %v", id, n, slept)
		}
	})

	t.Run("exhausted", func(t *testing.T) {
		n := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n++
			http.Error(w, "down", http.StatusInternalServerError)
		}))
		defer srv.Close()
		var slept []time.Duration
		sender := testSender(srv)
		sender.Max5xxRetries = 3
		sender.Sleep = func(d time.Duration) { slept = append(slept, d) }
		sender.Backoff = func(int) time.Duration { return time.Millisecond }
		_, err := sender.Send(context.Background(), discordURL("tok_12345678"), mustContent(t, "hi"))
		if !errors.Is(err, ErrTransport) || !strings.Contains(err.Error(), "500") {
			t.Fatal(err)
		}
		if n != 4 || len(slept) != 3 {
			t.Fatalf("requests %d slept %d", n, len(slept))
		}
	})
}

func TestSendNetworkErrorRedactsURL(t *testing.T) {
	const token = "superSecretToken_1"
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	api := srv.URL
	srv.Close()

	sender := &Sender{
		APIURL:        api,
		HTTPClient:    &http.Client{Timeout: time.Second},
		Sleep:         func(time.Duration) {},
		Backoff:       func(int) time.Duration { return 0 },
		Max5xxRetries: 1,
	}
	_, err := sender.Send(context.Background(), discordURL(token), mustContent(t, "hi"))
	if !errors.Is(err, ErrTransport) {
		t.Fatal(err)
	}
	if strings.Contains(err.Error(), token) {
		t.Fatal(err)
	}
}

func testSender(srv *httptest.Server) *Sender {
	return &Sender{
		APIURL:     srv.URL,
		HTTPClient: srv.Client(),
		Sleep:      func(time.Duration) {},
		Backoff:    func(int) time.Duration { return 0 },
	}
}

func discordURL(token string) string {
	return "https://discord.com/api/webhooks/99/" + token
}

func mustContent(t *testing.T, content string) Message {
	t.Helper()
	msg := mustParse(t, `{"content":"`+content+`"}`)
	if err := Prepare(msg); err != nil {
		t.Fatal(err)
	}
	return *msg
}
