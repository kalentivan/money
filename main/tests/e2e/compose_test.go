//go:build e2e

package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestBookingPaymentRefund(t *testing.T) {
	app := os.Getenv("E2E_APP_URL")
	if app == "" {
		app = "http://localhost:8080"
	}
	gateway := os.Getenv("E2E_GATEWAY_URL")
	if gateway == "" {
		gateway = "http://localhost:8000"
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 15 * time.Second}
	call := func(method, path string, input any, out any) int {
		t.Helper()
		var body io.Reader
		if input != nil {
			raw, e := json.Marshal(input)
			if e != nil {
				t.Fatal(e)
			}
			body = strings.NewReader(string(raw))
		}
		req, e := http.NewRequest(method, app+path, body)
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			data, _ := io.ReadAll(resp.Body)
			t.Fatalf("%s %s => %d %s", method, path, resp.StatusCode, data)
		}
		if out != nil {
			if e = json.NewDecoder(resp.Body).Decode(out); e != nil {
				t.Fatal(e)
			}
		}
		return resp.StatusCode
	}
	call("POST", "/auth/demo-login", map[string]string{"user_id": "20000000-0000-4000-8000-000000000001"}, nil)
	var events []struct {
		ID    string `json:"id"`
		Seats []struct {
			ID string `json:"id"`
		} `json:"seats"`
	}
	call("GET", "/api/events", nil, &events)
	if len(events) == 0 || len(events[0].Seats) == 0 {
		t.Fatal("no future event with free seats")
	}
	var b struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	call("POST", "/api/bookings", map[string]any{"event_id": events[0].ID, "seat_ids": []string{events[0].Seats[0].ID}}, &b)
	var payment struct {
		PageURL string `json:"page_url"`
	}
	call("POST", "/api/bookings/"+b.ID+"/payment", nil, &payment)
	deadline := time.Now().Add(60 * time.Second)
	for payment.PageURL == "" && time.Now().Before(deadline) {
		time.Sleep(250 * time.Millisecond)
		call("GET", "/api/bookings/"+b.ID+"/payment", nil, &payment)
	}
	if payment.PageURL == "" {
		t.Fatal("RabbitMQ did not deliver the payment request")
	}
	resp, e := client.Get(payment.PageURL)
	if e != nil {
		t.Fatal(e)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("checkout=%d", resp.StatusCode)
	}
	parsed, _ := url.Parse(gateway)
	csrf := ""
	for _, cookie := range jar.Cookies(parsed) {
		if cookie.Name == "csrf_token" {
			csrf = cookie.Value
		}
	}
	if csrf == "" {
		t.Fatal("missing checkout csrf")
	}
	id := payment.PageURL[strings.LastIndex(payment.PageURL, "/")+1:]
	resp, e = client.PostForm(gateway+"/api/pay/"+id, url.Values{"card_number": {"4444444444444444"}, "expiry": {"12/29"}, "cvv": {"123"}, "email": {"e2e@example.test"}, "csrf_token": {csrf}})
	if e != nil {
		t.Fatal(e)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("card payment=%d", resp.StatusCode)
	}
	resp, e = client.PostForm(gateway+"/otp/verify/"+id, url.Values{"otp_code": {"1234"}})
	if e != nil {
		t.Fatal(e)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("otp=%d", resp.StatusCode)
	}
	waitStatus := func(status string) {
		t.Helper()
		deadline := time.Now().Add(60 * time.Second)
		for time.Now().Before(deadline) {
			call("GET", "/api/bookings/"+b.ID, nil, &b)
			if b.Status == status {
				return
			}
			time.Sleep(250 * time.Millisecond)
		}
		t.Fatalf("booking status=%s, want %s", b.Status, status)
	}
	waitStatus("paid")
	var tickets []struct {
		Code   string `json:"code"`
		Status string `json:"status"`
	}
	call("GET", "/api/bookings/"+b.ID+"/tickets", nil, &tickets)
	if len(tickets) != 1 || tickets[0].Code == "" || tickets[0].Status != "valid" {
		t.Fatal("paid order has no valid ticket")
	}
	call("POST", "/api/bookings/"+b.ID+"/refund", nil, nil)
	waitStatus("refunded")
	call("GET", "/api/bookings/"+b.ID+"/tickets", nil, &tickets)
	if tickets[0].Status != "refunded" {
		t.Fatal("ticket not refunded")
	}
}
