package main

import (
	"context"
	"encoding/json"
	"fmt"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const modernChallenge = "2$10000$5A1711$2000$5A1722"
const modernAnswer = "5A1722$1798a1672bca7c6463d6b245f82b53703b0f50813401b03e4045a5861e689adb"
const ahaFixture = `<devicelist><device identifier="PLUG 1"><name>Fixture Plug</name><present>1</present><switch><state>0</state></switch><powermeter><power>0</power><energy>1200</energy><voltage>230000</voltage></powermeter><temperature><celsius>215</celsius></temperature></device></devicelist>`
const restFixture = `[{"UID":"GRID-1","name":"Supply","unitType":"avmMeter","interfaces":{"multimeterInterface":{"state":"valid","power":320000,"energy":12500}}},{"UID":"GRID-2","name":"Feed-in","unitType":"avmMeterFeedIn","interfaces":{"multimeterInterface":{"state":"valid","power":0,"energy":7250}}},{"UID":"PLUG-REST","name":"Plug","interfaces":{"temperatureInterface":{"state":"valid","celsius":20.4},"onOffInterface":{"state":"valid","active":false},"multimeterInterface":{"state":"valid","power":12340,"energy":999,"current":200,"voltage":230000}}}]`

func fixtureVoucher(endpoint, mode, ain string) map[string]any {
	return map[string]any{"endpoint": endpoint, "username": "fixture", "password": "1example!", "api": mode, "ain": ain, "remote_id": ain, "interval_seconds": 10}
}
func fixtureServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login_sid.lua":
			if r.Method == "GET" {
				fmt.Fprintf(w, `<SessionInfo><SID>0000000000000000</SID><Challenge>%s</Challenge><BlockTime>0</BlockTime></SessionInfo>`, modernChallenge)
				return
			}
			if r.Method != "POST" || r.ParseForm() != nil || r.Form.Get("username") != "fixture" || r.Form.Get("response") != modernAnswer {
				http.Error(w, "bad login", 403)
				return
			}
			fmt.Fprint(w, `<SessionInfo><SID>0123456789abcdef</SID><BlockTime>0</BlockTime></SessionInfo>`)
		case "/webservices/homeautoswitch.lua":
			if r.Method != "GET" || r.URL.Query().Get("switchcmd") != "getdevicelistinfos" || r.URL.Query().Get("sid") != "0123456789abcdef" {
				http.Error(w, "bad request", 403)
				return
			}
			fmt.Fprint(w, ahaFixture)
		case "/api/v0/smarthome/overview/units":
			if r.Method != "GET" || r.Header.Get("Authorization") != "AVM-SID 0123456789abcdef" {
				http.Error(w, "bad request", 403)
				return
			}
			fmt.Fprint(w, restFixture)
		default:
			http.NotFound(w, r)
		}
	}))
}
func TestChallengeVectors(t *testing.T) {
	for _, c := range []struct{ ch, p, want string }{{modernChallenge, "1example!", modernAnswer}, {"1234567z", "äbc", "1234567z-9e224a41eeefa284df7bb0f26c2913e2"}} {
		got, e := challengeResponse(c.ch, c.p)
		if e != nil || got != c.want {
			t.Fatal("challenge mismatch", e)
		}
	}
	if _, e := challengeResponse("2$999999999$aa$2000$bb", "x"); e == nil {
		t.Fatal("unbounded challenge")
	}
}
func TestProfilesSDKDiscoveryAndReconcile(t *testing.T) {
	s := fixtureServer(t)
	defer s.Close()
	for _, c := range []struct {
		mode, ain string
		expected  map[string]any
	}{{"aha", "PLUG1", map[string]any{"power": 0.0, "energy": 1.2, "voltage": 230.0, "temperature": 21.5, "switch_state": false}}, {"rest", "GRID-1", map[string]any{"power": 320.0, "energy": 12.5}}, {"rest", "GRID-2", map[string]any{"power": 0.0, "energy": 7.25}}, {"rest", "PLUG-REST", map[string]any{"power": 12.34, "energy": 0.999, "temperature": 20.4, "switch_state": false}}} {
		t.Run(c.ain, func(t *testing.T) {
			h := newHandler(sdk.ConnectorInfo{})
			v := fixtureVoucher(s.URL, c.mode, c.ain)
			d, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: marshal(v), Page: 1, PageSize: 10})
			if e != nil || len(d.List) != 1 {
				t.Fatal("discovery failed", e)
			}
			var pc map[string]any
			_ = json.Unmarshal([]byte(d.List[0].ProtocolConfig), &pc)
			if pc["remote_id"] != c.ain || pc["device_number"] != d.List[0].DeviceNumber || strings.Contains(d.List[0].ProtocolConfig, "1example!") {
				t.Fatal("external identity or credential leak")
			}
			platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer runtime" {
					w.WriteHeader(403)
					return
				}
				json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"voucher": v, "devices": []any{map[string]any{"id": "bind1", "device_number": "svc-platform", "protocol_config": pc, "voucher": map[string]any{"username": "mqtt-fake"}}}}}})
			}))
			defer platform.Close()
			h.info.BackendURL = platform.URL
			h.info.RuntimeToken = "runtime"
			h.info.ServiceIdentifier = "fritz-aha-local"
			if e := reconcileOnce(context.Background(), sdk.NewPlatformClient(h.info, nil), h); e != nil || len(h.jobs()) != 1 {
				t.Fatal("reconcile", e)
			}
			var count int
			h.publishOverride = func(id, token string, p map[string]any, online bool) error {
				if id != "bind1" || token != "mqtt-fake" || !online {
					t.Fatal("wrong publication")
				}
				for k, w := range c.expected {
					if p[k] != w {
						t.Fatalf("%s got %v want %v", k, p[k], w)
					}
				}
				count++
				return nil
			}
			h.runJob(context.Background(), h.jobs()[0])
			if count != 1 {
				t.Fatal("no publication")
			}
			h.OnDeviceDelete(context.Background(), sdk.DeviceDeleteRequest{DeviceID: "bind1"})
			if len(h.jobs()) != 0 {
				t.Fatal("unbind failed")
			}
		})
	}
}
func TestSessionExpiryBlockAndCredentialIsolation(t *testing.T) {
	var logins, queries atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login_sid.lua" {
			if r.Method == "GET" {
				fmt.Fprintf(w, `<SessionInfo><SID>0000000000000000</SID><Challenge>%s</Challenge></SessionInfo>`, modernChallenge)
				return
			}
			logins.Add(1)
			fmt.Fprint(w, `<SessionInfo><SID>0123456789abcdef</SID></SessionInfo>`)
			return
		}
		if queries.Add(1) == 1 {
			w.WriteHeader(403)
			return
		}
		fmt.Fprint(w, ahaFixture)
	}))
	defer s.Close()
	v := fixtureVoucher(s.URL, "aha", "PLUG1")
	c, e := parseConfig(v)
	if e != nil {
		t.Fatal(e)
	}
	h := newHandler(sdk.ConnectorInfo{})
	st, _ := h.stateFor(c)
	if _, _, e = st.samplesDue(context.Background(), c); e != nil || logins.Load() != 2 {
		t.Fatal("session renew failed", e)
	}
	if _, _, e = st.samplesDue(context.Background(), c); e != nil || logins.Load() != 2 {
		t.Fatal("cache failed")
	}
	v["password"] = "other"
	c2, _ := parseConfig(v)
	st2, _ := h.stateFor(c2)
	if st == st2 {
		t.Fatal("credential cache reused")
	}
	blocked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<SessionInfo><SID>0000000000000000</SID><BlockTime>30</BlockTime></SessionInfo>`)
	}))
	defer blocked.Close()
	c.Endpoint = blocked.URL
	bs, _ := h.stateFor(c)
	_, _, e = bs.samplesDue(context.Background(), c)
	if e == nil || time.Until(bs.next) < 29*time.Second {
		t.Fatal("blocktime ignored")
	}
}
func TestInvalidAndNoWrite(t *testing.T) {
	a, e := mapAHA([]byte(`<devicelist><device identifier="x"><present>0</present><powermeter><power>inval</power></powermeter></device></devicelist>`), time.Now())
	if e != nil || len(a) != 1 || a[0].Err == nil || len(a[0].Values) != 0 {
		t.Fatal("invalid value mapped as zero")
	}
	r, e := mapREST([]byte(`[{"UID":"x","interfaces":{"multimeterInterface":{"state":"invalid","power":0}}}]`), time.Now())
	if e != nil || r[0].Err == nil {
		t.Fatal("invalid REST state")
	}
	h := newHandler(sdk.ConnectorInfo{})
	sv := httptest.NewServer(sdk.NewServer(sdk.ConnectorInfo{ServiceIdentifier: "fritz-aha-local", InstanceID: "test"}, h))
	defer sv.Close()
	resp, e := http.Post(sv.URL+"/api/v1/device/command", "application/json", strings.NewReader(`{"device_id":"x","command":{"switch_state":true}}`))
	if e != nil {
		t.Fatal(e)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 300 {
		t.Fatal("write accepted")
	}
}

func TestAssignedPlugModelsReplay(t *testing.T) {
	for _, model := range []string{"FRITZ!DECT 200", "FRITZ!DECT 210", "FRITZ!Powerline 546E", "FRITZ!Smart Energy 200", "FRITZ!Smart Energy 210"} {
		t.Run(model, func(t *testing.T) {
			// These are generated same-protocol model replays, not measurements from real hardware.
			body := strings.Replace(ahaFixture, "<name>Fixture Plug</name>", "<name>"+model+"</name>", 1)
			if model == "FRITZ!Powerline 546E" {
				body = strings.Replace(body, "<temperature><celsius>215</celsius></temperature>", "", 1)
			}
			a, e := mapAHA([]byte(body), time.Now())
			if e != nil || len(a) != 1 || a[0].Err != nil || a[0].Name != model || a[0].Values["power"] != 0.0 || a[0].Values["energy"] != 1.2 {
				t.Fatal("model replay failed", e)
			}
			if model == "FRITZ!Powerline 546E" {
				if _, ok := a[0].Values["temperature"]; ok {
					t.Fatal("absent optional temperature fabricated")
				}
			}
		})
	}
}
