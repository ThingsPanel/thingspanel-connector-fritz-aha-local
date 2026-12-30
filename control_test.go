package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func controlFixture(state string) string {
	return `<devicelist><device identifier="08761 1234567" manufacturer="AVM" productname="FRITZ!DECT 200" functionbitmask="896"><present>1</present><txbusy>0</txbusy><switch><state>` + state + `</state><lock>0</lock><devicelock>0</devicelock></switch></device></devicelist>`
}
func model210(s string) string { return strings.ReplaceAll(s, "FRITZ!DECT 200", "FRITZ!DECT 210") }
func TestControlVendorAckAndIndependentIdentityReadback(t *testing.T) {
	for _, tc := range []struct {
		name, start, want, ack, after string
		preTransform                  func(string) string
		postTransform                 func(string) string
		wantWrites, wantReads         int
		success                       bool
	}{
		{"on", "0", "1", "1", "1", nil, nil, 1, 2, true},
		{"off", "1", "0", "0", "0", nil, nil, 1, 2, true},
		{"DECT 210 on", "0", "1", "1", "1", model210, model210, 1, 2, true},
		{"DECT 210 off", "1", "0", "0", "0", model210, model210, 1, 2, true},
		{"DECT 210 readback wrong model", "0", "1", "1", "1", model210, func(s string) string { return strings.ReplaceAll(s, "FRITZ!DECT 200", "FRITZ!Smart Energy 250") }, 1, 2, false},
		{"DECT 210 mismatch", "0", "1", "1", "0", model210, model210, 1, 2, false},
		{"ack wrong", "0", "1", "0", "1", nil, nil, 1, 1, false},
		{"ack malformed", "0", "1", "1x", "1", nil, nil, 1, 1, false},
		{"ack unauthorized", "0", "1", "inval", "1", nil, nil, 1, 1, false},
		{"readback unchanged", "0", "1", "1", "0", nil, nil, 1, 2, false},
		{"readback other AIN", "0", "1", "1", "1", nil, func(s string) string { return strings.ReplaceAll(s, "08761 1234567", "08761 0000000") }, 1, 2, false},
		{"readback malformed", "0", "1", "1", "1", nil, func(string) string { return "<invalid>" }, 1, 2, false},
		{"missing AIN", "0", "1", "1", "1", func(s string) string { return strings.ReplaceAll(s, "08761 1234567", "08761 0000000") }, nil, 0, 1, false},
		{"locked", "0", "1", "1", "1", func(s string) string { return strings.ReplaceAll(s, "<lock>0", "<lock>1") }, nil, 0, 1, false},
		{"device locked", "0", "1", "1", "1", func(s string) string { return strings.ReplaceAll(s, "<devicelock>0", "<devicelock>1") }, nil, 0, 1, false},
		{"busy", "0", "1", "1", "1", func(s string) string { return strings.ReplaceAll(s, "<txbusy>0", "<txbusy>1") }, nil, 0, 1, false},
		{"absent", "0", "1", "1", "1", func(s string) string { return strings.ReplaceAll(s, "<present>1", "<present>0") }, nil, 0, 1, false},
		{"meter only", "0", "1", "1", "1", func(s string) string { return strings.ReplaceAll(s, "FRITZ!DECT 200", "FRITZ!Smart Energy 250") }, nil, 0, 1, false},
		{"wrong capability", "0", "1", "1", "1", func(s string) string { return strings.ReplaceAll(s, "896", "128") }, nil, 0, 1, false},
		{"duplicate conflicting state", "0", "1", "1", "1", func(s string) string {
			return strings.ReplaceAll(s, "<state>0</state>", "<state>1</state><state>0</state>")
		}, nil, 0, 1, false},
		{"duplicate identity", "0", "1", "1", "1", func(s string) string {
			v := strings.TrimSuffix(strings.TrimPrefix(s, "<devicelist>"), "</devicelist>")
			return "<devicelist>" + v + v + "</devicelist>"
		}, nil, 0, 1, false},
		{"timeout", "0", "1", "TIMEOUT", "1", nil, nil, 1, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			reads, writes := 0, 0
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch r.URL.Path {
				case "/login_sid.lua":
					if r.Method == "GET" {
						fmt.Fprintf(w, `<SessionInfo><SID>0000000000000000</SID><Challenge>%s</Challenge></SessionInfo>`, modernChallenge)
						return
					}
					if r.Method != "POST" || r.ParseForm() != nil || r.Form.Get("username") != "fixture" || r.Form.Get("response") != modernAnswer {
						http.Error(w, "login rejected", 403)
						return
					}
					fmt.Fprint(w, `<SessionInfo><SID>0123456789abcdef</SID></SessionInfo>`)
				case "/webservices/homeautoswitch.lua":
					q := r.URL.Query()
					if r.Method != "GET" || q.Get("sid") != "0123456789abcdef" {
						http.Error(w, "auth rejected", 403)
						return
					}
					switch q.Get("switchcmd") {
					case "getdevicelistinfos":
						reads++
						state, tr := tc.start, tc.preTransform
						if writes > 0 {
							state, tr = tc.after, tc.postTransform
						}
						body := controlFixture(state)
						if tr != nil {
							body = tr(body)
						}
						fmt.Fprint(w, body)
					case "setswitchon", "setswitchoff":
						writes++
						if q.Get("ain") != "087611234567" || ((q.Get("switchcmd") == "setswitchon") != (tc.want == "1")) {
							http.Error(w, "wrong target", 403)
							return
						}
						if tc.ack == "TIMEOUT" {
							<-r.Context().Done()
							return
						}
						fmt.Fprint(w, tc.ack)
					default:
						http.Error(w, "unsupported", 403)
					}
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			c, err := parseConfig(fixtureVoucher(server.URL, "aha", "087611234567"))
			if err != nil {
				t.Fatal(err)
			}
			client := server.Client()
			client.Transport.(*http.Transport).DisableKeepAlives = true
			client.Timeout = 300 * time.Millisecond
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			err = applySwitch(ctx, c, client, "087611234567", tc.want == "1")
			if (err == nil) != tc.success {
				t.Fatalf("success %v err %v", tc.success, err)
			}
			mu.Lock()
			defer mu.Unlock()
			if writes != tc.wantWrites || reads != tc.wantReads {
				t.Fatalf("reads=%d writes=%d expected=%d/%d", reads, writes, tc.wantReads, tc.wantWrites)
			}
		})
	}
}

func TestControlOptInIdentityAndTLS(t *testing.T) {
	assets, e := parseControlAssets(`{"bound":{"endpoint":"https://127.0.0.1:1234","ain":"AIN1"}}`)
	if e != nil {
		t.Fatal(e)
	}
	for _, raw := range []string{`{"bound":{"endpoint":"http://test","ain":"AIN1"}}`, `{"bound":{"endpoint":"https://test","ain":"A IN1"}}`, `{"bound":{"endpoint":"https://test","ain":"AIN1"},"bound":{"endpoint":"https://test","ain":"AIN2"}}`, `{"bound":{"endpoint":"https://test","ain":"AIN1","target":true}}`} {
		if _, e := parseControlAssets(raw); e == nil {
			t.Fatal("invalid allowlist accepted")
		}
	}
	c, e := parseConfig(fixtureVoucher("https://127.0.0.1:1234", "aha", "AIN1"))
	if e != nil {
		t.Fatal(e)
	}
	b := &binding{config: c, raw: map[string]any{}, remoteID: "AIN1"}
	if controlAuthorized(assets, "bound", b) {
		t.Fatal("no opt-in")
	}
	b.raw["enable_switch_control"] = true
	if controlAuthorized(assets, "bound", b) {
		t.Fatal("inactive platform binding allowed")
	}
	b.raw["platform_active"] = true
	if !controlAuthorized(assets, "bound", b) {
		t.Fatal("exact control denied")
	}
	if controlAuthorized(assets, "other", b) {
		t.Fatal("scope leaked")
	}
	b.remoteID = "AIN2"
	if controlAuthorized(assets, "bound", b) {
		t.Fatal("mismatched AIN")
	}
	b.remoteID = "AIN1"
	b.config.API = "rest"
	if controlAuthorized(assets, "bound", b) {
		t.Fatal("REST not implemented")
	}
}

func TestCancelBeforeMutation(t *testing.T) {
	var writes int
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gate := make(chan struct{})
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login_sid.lua" {
			fmt.Fprint(w, `<SessionInfo><SID>0123456789abcdef</SID></SessionInfo>`)
			return
		}
		switch r.URL.Query().Get("switchcmd") {
		case "getdevicelistinfos":
			close(gate)
			<-r.Context().Done()
		case "setswitchon":
			writes++
			fmt.Fprint(w, "1")
		}
	}))
	defer up.Close()
	c, e := parseConfig(fixtureVoucher(up.URL, "aha", "087611234567"))
	if e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { done <- applySwitch(ctx, c, up.Client(), "087611234567", true) }()
	<-gate
	cancel()
	if e := <-done; e == nil {
		t.Fatal("canceled control accepted")
	}
	if writes != 0 {
		t.Fatal("write after canceled authority")
	}
}
