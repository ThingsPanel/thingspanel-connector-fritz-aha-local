package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync"
)

const modernChallenge = "2$10000$5A1711$2000$5A1722"
const modernAnswer = "5A1722$1798a1672bca7c6463d6b245f82b53703b0f50813401b03e4045a5861e689adb"
const restFixture = `[{"UID":"GRID-1","name":"Supply","unitType":"avmMeter","interfaces":{"multimeterInterface":{"state":"valid","power":320000,"energy":12500}}},{"UID":"GRID-2","name":"Feed-in","unitType":"avmMeterFeedIn","interfaces":{"multimeterInterface":{"state":"valid","power":0,"energy":7250}}},{"UID":"PLUG-REST","name":"Plug","interfaces":{"temperatureInterface":{"state":"valid","celsius":20.4},"onOffInterface":{"state":"valid","active":false},"multimeterInterface":{"state":"valid","power":12340,"energy":999,"current":200,"voltage":230000}}}]`
const allowedAIN = "087611234567"
const deniedAIN = "087610000000"

type fixtureAudit struct {
	AllowedState         bool `json:"allowed_state"`
	DeniedState          bool `json:"denied_state"`
	AllowedWrites        int  `json:"allowed_writes"`
	DeniedWrites         int  `json:"denied_writes"`
	IndependentReadbacks int  `json:"independent_readbacks"`
	MismatchReadbacks    int  `json:"mismatch_readbacks"`
}

func fixtureModels(mode string) (string, string) {
	switch mode {
	case "", "200":
		return "FRITZ!DECT 200", "FRITZ!DECT 210"
	case "210":
		return "FRITZ!DECT 210", "FRITZ!DECT 200"
	default:
		log.Fatal("unsupported fixture model")
		return "", ""
	}
}
func main() {
	allowedModel, deniedModel := fixtureModels(os.Getenv("TP819_P017_CONTROL_MODEL"))
	var mu sync.Mutex
	sessions := map[string]bool{}
	var sequence uint64
	audit := fixtureAudit{}
	pendingReadback := map[string]bool{}
	mismatch := map[string]bool{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login_sid.lua", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<SessionInfo><SID>0000000000000000</SID><Challenge>%s</Challenge><BlockTime>0</BlockTime></SessionInfo>`, modernChallenge)
	})
	mux.HandleFunc("POST /login_sid.lua", func(w http.ResponseWriter, r *http.Request) {
		if r.ParseForm() != nil || r.Form.Get("username") != "fixture" || r.Form.Get("response") != modernAnswer {
			http.Error(w, "denied", 403)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		sequence++
		sid := fmt.Sprintf("%016x", sequence)
		sessions[sid] = true
		fmt.Fprintf(w, `<SessionInfo><SID>%s</SID><BlockTime>0</BlockTime></SessionInfo>`, sid)
	})
	mux.HandleFunc("GET /webservices/homeautoswitch.lua", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		q := r.URL.Query()
		sid := q.Get("sid")
		if !sessions[sid] {
			http.Error(w, "denied", 403)
			return
		}
		flag := func(b bool) int {
			if b {
				return 1
			}
			return 0
		}
		switch q.Get("switchcmd") {
		case "getdevicelistinfos":
			if pendingReadback[sid] {
				delete(pendingReadback, sid)
				audit.IndependentReadbacks++
				if mismatch[sid] {
					delete(mismatch, sid)
					audit.MismatchReadbacks++
				}
			}
			fmt.Fprintf(w, `<devicelist><device identifier="08761 1234567" manufacturer="AVM" productname="%s" functionbitmask="896"><name>Allowed fixture plug</name><present>1</present><txbusy>0</txbusy><switch><state>%d</state><lock>0</lock><devicelock>0</devicelock></switch><powermeter><power>0</power><energy>1200</energy><voltage>230000</voltage></powermeter><temperature><celsius>215</celsius></temperature></device><device identifier="08761 0000000" manufacturer="AVM" productname="%s" functionbitmask="896"><name>Denied fixture plug</name><present>1</present><txbusy>0</txbusy><switch><state>%d</state><lock>0</lock><devicelock>0</devicelock></switch><powermeter><power>0</power><energy>1200</energy><voltage>230000</voltage></powermeter><temperature><celsius>215</celsius></temperature></device></devicelist>`, allowedModel, flag(audit.AllowedState), deniedModel, flag(audit.DeniedState))
		case "setswitchon", "setswitchoff":
			if r.TLS == nil {
				http.Error(w, "fixture control requires TLS", 403)
				return
			}
			want := q.Get("switchcmd") == "setswitchon"
			switch q.Get("ain") {
			case allowedAIN:
				audit.AllowedWrites++
				pendingReadback[sid] = true
				if want {
					audit.AllowedState = true
				} else {
					mismatch[sid] = true
				} // independent readback remains on despite valid off ACK
			case deniedAIN:
				audit.DeniedWrites++
				audit.DeniedState = want
				pendingReadback[sid] = true
			default:
				http.Error(w, "bad target", 403)
				return
			}
			fmt.Fprint(w, flag(want))
		default:
			http.Error(w, "unsupported", 403)
		}
	})
	mux.HandleFunc("GET /api/v0/smarthome/overview/units", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		sid := r.Header.Get("Authorization")
		if len(sid) != 24 || sid[:8] != "AVM-SID " || !sessions[sid[8:]] {
			http.Error(w, "denied", 403)
			return
		}
		fmt.Fprint(w, restFixture)
	})
	mux.HandleFunc("GET /fixture/audit", func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil {
			http.Error(w, "TLS required", 403)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(audit)
	})
	go func() { log.Fatal(http.ListenAndServe(":8080", mux)) }()
	log.Fatal(http.ListenAndServeTLS(":8443", "/fixture-tls/server.crt", "/fixture-tls/server.key", mux))
}
