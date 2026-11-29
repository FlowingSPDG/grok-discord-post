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
	body := []byte("{\"content\":\"hi\",\"allowed_mentions\":{\"parse\":[]}}\n")
	var gotBody []byte
	var gotQuery string
	var gotType, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		gotType = r.Header.Get("Content-Type")
		gotUA = r.Header.Get("User-Agent")
		b, _ := io.ReadAll(r.Body)
		gotBody = b
		if r.Method != http.MethodPost {
			t.Errorf("method %s", r.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"id":"123456789012345678","channel_id":"42"}`)
	}))
	defer srv.Close()

	var slept []time.Duration
	sender := testSender(srv, &slept)
	res, err := sender.Send(context.Background(), srv.URL+"/api/webhooks/99/"+token+"?thread_id=55", body)
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != "123456789012345678" || res.ChannelID != "42" {
		t.Fatalf("%+v", res)
	}
	if gotQuery != "thread_id=55&wait=true" && gotQuery != "wait=true&thread_id=55" {
		t.Fatalf("query %q", gotQuery)
	}
	if !strings.Contains(gotQuery, "wait=true") || !strings.Contains(gotQuery, "thread_id=55") {
		t.Fatalf("query %q", gotQuery)
	}
	if gotType != "application/json" {
		t.Fatalf("content-type %s", gotType)
	}
	if gotUA == "" || strings.Contains(gotUA, token) {
		t.Fatalf("user agent %q", gotUA)
	}
	if string(gotBody) != string(body) {
		t.Fatalf("body %q", gotBody)
	}
	if len(slept) != 0 {
		t.Fatalf("slept %v", slept)
	}
}

func TestSendNoContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	res, err := testSender(srv, nil).Send(context.Background(), srv.URL+"/hook", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != "" {
		t.Fatal(res.ID)
	}
}

func TestSend429ThenSuccess(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "9")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"message":"You are being rate limited.","retry_after":0.25,"global":false}`)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"id":"7"}`)
	}))
	defer srv.Close()

	var slept []time.Duration
	sender := testSender(srv, &slept)
	res, err := sender.Send(context.Background(), srv.URL+"/hook", []byte(`{"content":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != "7" || n != 2 {
		t.Fatalf("id %s requests %d", res.ID, n)
	}
	if len(slept) != 1 || slept[0] != 250*time.Millisecond {
		t.Fatalf("slept %v", slept)
	}
}

func TestSend429UsesHeaderAndStopsWhenTooLong(t *testing.T) {
	t.Run("header", func(t *testing.T) {
		n := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n++
			if n == 1 {
				w.Header().Set("Retry-After", "0.5")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()
		var slept []time.Duration
		if _, err := testSender(srv, &slept).Send(context.Background(), srv.URL, []byte(`{}`)); err != nil {
			t.Fatal(err)
		}
		if len(slept) != 1 || slept[0] != 500*time.Millisecond {
			t.Fatalf("slept %v", slept)
		}
	})

	t.Run("cap", func(t *testing.T) {
		n := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n++
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"retry_after":120}`)
		}))
		defer srv.Close()
		var slept []time.Duration
		sender := testSender(srv, &slept)
		sender.MaxRetryAfter = 30 * time.Second
		_, err := sender.Send(context.Background(), srv.URL, []byte(`{}`))
		if !errors.Is(err, ErrTransport) || !strings.Contains(err.Error(), "exceeds") {
			t.Fatal(err)
		}
		if n != 1 || len(slept) != 0 {
			t.Fatalf("requests %d slept %v", n, slept)
		}
	})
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
	var slept []time.Duration
	_, err := testSender(srv, &slept).Send(context.Background(), srv.URL+"/api/webhooks/1/"+token, []byte(`{}`))
	if !errors.Is(err, ErrRejected) {
		t.Fatal(err)
	}
	if errors.Is(err, ErrTransport) {
		t.Fatal("4xx classified as transport")
	}
	if !strings.Contains(err.Error(), "HTTP 400") || !strings.Contains(err.Error(), "50035") {
		t.Fatal(err)
	}
	if strings.Contains(err.Error(), token) {
		t.Fatal(err)
	}
	if n != 1 || len(slept) != 0 {
		t.Fatalf("requests %d slept %v", n, slept)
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
		sender := testSender(srv, &slept)
		sender.Backoff = func(retry int) time.Duration { return time.Duration(retry) * time.Millisecond }
		res, err := sender.Send(context.Background(), srv.URL, []byte(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		if res.ID != "9" || n != 2 || len(slept) != 1 || slept[0] != time.Millisecond {
			t.Fatalf("id %s requests %d slept %v", res.ID, n, slept)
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
		sender := testSender(srv, &slept)
		sender.Max5xxRetries = 3
		sender.Backoff = func(int) time.Duration { return time.Millisecond }
		_, err := sender.Send(context.Background(), srv.URL, []byte(`{}`))
		if !errors.Is(err, ErrTransport) || strings.Contains(err.Error(), "HTTP 400") {
			t.Fatal(err)
		}
		if !strings.Contains(err.Error(), "HTTP 500") {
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
	raw := srv.URL + "/api/webhooks/123/" + token
	srv.Close()

	sender := &Sender{
		Client:        &http.Client{Timeout: time.Second},
		Sleep:         func(time.Duration) {},
		Backoff:       func(int) time.Duration { return 0 },
		Max5xxRetries: 1,
	}
	_, err := sender.Send(context.Background(), raw, []byte(`{}`))
	if !errors.Is(err, ErrTransport) {
		t.Fatal(err)
	}
	if strings.Contains(err.Error(), token) || strings.Contains(err.Error(), raw) {
		t.Fatal(err)
	}
}

func TestRetryDelayAndBackoff(t *testing.T) {
	d, err := retryDelay([]byte(`{"retry_after":0.25}`), nil, 30*time.Second)
	if err != nil || d != 250*time.Millisecond {
		t.Fatalf("%v %v", d, err)
	}
	header := make(http.Header)
	header.Set("Retry-After", "5")
	d, err = retryDelay([]byte(`{"retry_after":0.25}`), header, 30*time.Second)
	if err != nil || d != 250*time.Millisecond {
		t.Fatalf("body should win: %v %v", d, err)
	}
	d, err = retryDelay([]byte(`{"retry_after":0}`), nil, 30*time.Second)
	if err != nil || d != 250*time.Millisecond {
		t.Fatalf("zero: %v %v", d, err)
	}
	if _, err := retryDelay([]byte(`{"retry_after":31}`), nil, 30*time.Second); err == nil {
		t.Fatal("expected cap error")
	}
	if defaultBackoff(1) != 200*time.Millisecond || defaultBackoff(2) != 400*time.Millisecond || defaultBackoff(3) != 800*time.Millisecond {
		t.Fatalf("%v %v %v", defaultBackoff(1), defaultBackoff(2), defaultBackoff(3))
	}
}

func testSender(srv *httptest.Server, slept *[]time.Duration) *Sender {
	return &Sender{
		Client: srv.Client(),
		Sleep: func(d time.Duration) {
			if slept != nil {
				*slept = append(*slept, d)
			}
		},
		Backoff: func(int) time.Duration { return 0 },
	}
}
