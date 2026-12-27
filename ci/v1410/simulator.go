package main

import (
	"fmt"
	"log"
	"net/http"
)

const modernChallenge = "2$10000$5A1711$2000$5A1722"
const modernAnswer = "5A1722$1798a1672bca7c6463d6b245f82b53703b0f50813401b03e4045a5861e689adb"
const ahaFixture = `<devicelist><device identifier="PLUG 1"><name>Fixture Plug</name><present>1</present><switch><state>0</state></switch><powermeter><power>0</power><energy>1200</energy><voltage>230000</voltage></powermeter><temperature><celsius>215</celsius></temperature></device></devicelist>`
const restFixture = `[{"UID":"GRID-1","name":"Supply","unitType":"avmMeter","interfaces":{"multimeterInterface":{"state":"valid","power":320000,"energy":12500}}},{"UID":"GRID-2","name":"Feed-in","unitType":"avmMeterFeedIn","interfaces":{"multimeterInterface":{"state":"valid","power":0,"energy":7250}}},{"UID":"PLUG-REST","name":"Plug","interfaces":{"temperatureInterface":{"state":"valid","celsius":20.4},"onOffInterface":{"state":"valid","active":false},"multimeterInterface":{"state":"valid","power":12340,"energy":999,"current":200,"voltage":230000}}}]`

func main() {
	http.HandleFunc("GET /login_sid.lua", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<SessionInfo><SID>0000000000000000</SID><Challenge>%s</Challenge><BlockTime>0</BlockTime></SessionInfo>`, modernChallenge)
	})
	http.HandleFunc("POST /login_sid.lua", func(w http.ResponseWriter, r *http.Request) {
		if r.ParseForm() != nil || r.Form.Get("username") != "fixture" || r.Form.Get("response") != modernAnswer {
			http.Error(w, "denied", 403)
			return
		}
		fmt.Fprint(w, `<SessionInfo><SID>0123456789abcdef</SID><BlockTime>0</BlockTime></SessionInfo>`)
	})
	http.HandleFunc("GET /webservices/homeautoswitch.lua", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("switchcmd") != "getdevicelistinfos" || r.URL.Query().Get("sid") != "0123456789abcdef" {
			http.Error(w, "denied", 403)
			return
		}
		fmt.Fprint(w, ahaFixture)
	})
	http.HandleFunc("GET /api/v0/smarthome/overview/units", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "AVM-SID 0123456789abcdef" {
			http.Error(w, "denied", 403)
			return
		}
		fmt.Fprint(w, restFixture)
	})
	log.Fatal(http.ListenAndServe(":8080", nil))
}
