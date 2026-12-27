package main

import (
	"context"
	"crypto/md5" // FRITZ!OS legacy challenge protocol only.
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"golang.org/x/crypto/pbkdf2"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type pollConfig struct {
	Endpoint        string
	Username        string
	Password        string
	API             string
	StaticDeviceID  string
	IntervalSeconds int
	TimeoutSeconds  int
}
type sample struct {
	ID, Name string
	Values   map[string]any
	Observed time.Time
	Err      error
}
type pollError struct {
	reason     string
	retryAfter time.Duration
}

func (e *pollError) Error() string { return e.reason }
func normalize(s string) string    { return strings.Join(strings.Fields(s), "") }
func parseConfig(v map[string]any) (pollConfig, error) {
	c := pollConfig{Endpoint: strings.TrimRight(value(v, "endpoint"), "/"), Username: value(v, "username"), API: value(v, "api"), StaticDeviceID: normalize(value(v, "ain")), IntervalSeconds: 30, TimeoutSeconds: 10}
	c.Password, _ = v["password"].(string)
	if n, ok := v["interval_seconds"]; ok {
		f, e := strconv.Atoi(strings.TrimSpace(toString(n)))
		if e != nil {
			return c, errors.New("invalid interval")
		}
		c.IntervalSeconds = f
	}
	u, e := url.Parse(c.Endpoint)
	if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return c, errors.New("endpoint must be HTTP(S) origin only")
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && blockedAddress(ip) {
		return c, errors.New("forbidden endpoint")
	}
	if c.API != "aha" && c.API != "rest" {
		return c, errors.New("api must be aha or rest")
	}
	if c.Username == "" || c.Password == "" || len(c.Username) > 256 || len(c.Password) > 1024 || len(c.StaticDeviceID) > 128 || c.IntervalSeconds < 10 || c.IntervalSeconds > 86400 {
		return c, errors.New("invalid credentials, AIN or poll interval")
	}
	return c, nil
}
func toString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		if t == math.Trunc(t) {
			return strconv.FormatFloat(t, 'f', 0, 64)
		}
	case int:
		return strconv.Itoa(t)
	}
	return ""
}
func groupKey(c pollConfig) string {
	b, _ := json.Marshal(c)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func deviceNumber(c pollConfig, id string) string {
	h := sha256.Sum256([]byte(strings.ToLower(c.Endpoint) + "\x00" + c.Username + "\x00" + c.API + "\x00" + id))
	return "fritz-" + hex.EncodeToString(h[:12])
}

var sidPattern = regexp.MustCompile(`^[0-9a-fA-F]{16}$`)

func validSID(s string) bool { return sidPattern.MatchString(s) && s != "0000000000000000" }
func challengeResponse(challenge, password string) (string, error) {
	if strings.HasPrefix(challenge, "2$") {
		p := strings.Split(challenge, "$")
		if len(p) != 5 {
			return "", errors.New("invalid challenge")
		}
		i1, e1 := strconv.Atoi(p[1])
		i2, e2 := strconv.Atoi(p[3])
		s1, e3 := hex.DecodeString(p[2])
		s2, e4 := hex.DecodeString(p[4])
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || i1 < 1 || i1 > 1000000 || i2 < 1 || i2 > 1000000 || len(s1) < 1 || len(s1) > 64 || len(s2) < 1 || len(s2) > 64 {
			return "", errors.New("invalid challenge bounds")
		}
		h1 := pbkdf2.Key([]byte(password), s1, i1, 32, sha256.New)
		h2 := pbkdf2.Key(h1, s2, i2, 32, sha256.New)
		return p[4] + "$" + hex.EncodeToString(h2), nil
	}
	if len(challenge) < 1 || len(challenge) > 128 || strings.ContainsAny(challenge, "\r\n$") {
		return "", errors.New("invalid legacy challenge")
	}
	var b []byte
	for _, r := range challenge + "-" + password {
		if r > 255 {
			r = '.'
		}
		var v [2]byte
		binary.LittleEndian.PutUint16(v[:], uint16(r))
		b = append(b, v[:]...)
	}
	h := md5.Sum(b)
	return challenge + "-" + hex.EncodeToString(h[:]), nil
}

type sessionInfo struct {
	XMLName   xml.Name `xml:"SessionInfo"`
	SID       string   `xml:"SID"`
	Challenge string   `xml:"Challenge"`
	BlockTime int      `xml:"BlockTime"`
}

func request(ctx context.Context, client *http.Client, method, target, body, sid string) ([]byte, int, error) {
	r, e := http.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	if e != nil {
		return nil, 0, errors.New("invalid request")
	}
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if sid != "" {
		r.Header.Set("Authorization", "AVM-SID "+sid)
	}
	resp, e := client.Do(r)
	if e != nil {
		return nil, 0, errors.New("FRITZ endpoint unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 {
		return nil, 429, &pollError{"rate limited", 60 * time.Second}
	}
	if resp.StatusCode != 200 {
		return nil, resp.StatusCode, nil
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 4<<20+1))
	if e != nil || len(b) > 4<<20 {
		return nil, 0, errors.New("invalid or oversized response")
	}
	return b, 200, nil
}
func login(ctx context.Context, c pollConfig, client *http.Client) (string, error) {
	target := c.Endpoint + "/login_sid.lua?version=2"
	b, status, e := request(ctx, client, http.MethodGet, target, "", "")
	if e != nil {
		return "", e
	}
	if status != 200 {
		return "", errors.New("session challenge rejected")
	}
	var info sessionInfo
	if xml.Unmarshal(b, &info) != nil {
		return "", errors.New("invalid session XML")
	}
	if info.BlockTime > 0 {
		return "", &pollError{"FRITZ login blocked", time.Duration(min(info.BlockTime, 86400)) * time.Second}
	}
	if validSID(info.SID) {
		return info.SID, nil
	}
	response, e := challengeResponse(info.Challenge, c.Password)
	if e != nil {
		return "", e
	}
	form := url.Values{"username": {c.Username}, "response": {response}}
	b, status, e = request(ctx, client, http.MethodPost, target, form.Encode(), "")
	if e != nil {
		return "", e
	}
	var result sessionInfo
	if status != 200 || xml.Unmarshal(b, &result) != nil {
		return "", errors.New("invalid login response")
	}
	if result.BlockTime > 0 {
		return "", &pollError{"FRITZ login blocked", time.Duration(min(result.BlockTime, 86400)) * time.Second}
	}
	if !validSID(result.SID) {
		return "", &pollError{"FRITZ login rejected", 60 * time.Second}
	}
	return result.SID, nil
}

type ahaDevice struct {
	AIN         string `xml:"identifier,attr"`
	Name        string `xml:"name"`
	Present     string `xml:"present"`
	Switch      string `xml:"switch>state"`
	Power       string `xml:"powermeter>power"`
	Energy      string `xml:"powermeter>energy"`
	Voltage     string `xml:"powermeter>voltage"`
	Temperature string `xml:"temperature>celsius"`
}
type ahaList struct {
	XMLName xml.Name    `xml:"devicelist"`
	Devices []ahaDevice `xml:"device"`
}

func parsedNumber(s string, divisor float64) (float64, bool) {
	n, e := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return n / divisor, e == nil && !math.IsInf(n, 0) && !math.IsNaN(n)
}
func mapAHA(b []byte, now time.Time) ([]sample, error) {
	var list ahaList
	if xml.Unmarshal(b, &list) != nil || len(list.Devices) > 10000 {
		return nil, errors.New("invalid AHA device list")
	}
	out := []sample{}
	for _, d := range list.Devices {
		s := sample{ID: normalize(d.AIN), Name: d.Name, Observed: now, Values: map[string]any{}}
		if s.ID == "" || len(s.ID) > 128 {
			continue
		}
		for _, f := range []struct {
			k, v string
			div  float64
		}{{"power", d.Power, 1000}, {"energy", d.Energy, 1000}, {"voltage", d.Voltage, 1000}, {"temperature", d.Temperature, 10}} {
			if n, ok := parsedNumber(f.v, f.div); ok {
				s.Values[f.k] = n
			}
		}
		if d.Switch == "0" || d.Switch == "1" {
			s.Values["switch_state"] = d.Switch == "1"
		}
		if d.Present != "1" || len(s.Values) == 0 {
			s.Err = errors.New("unavailable AHA measurement")
		}
		if len(s.Values) > 0 || d.Power != "" || d.Energy != "" || d.Switch != "" || d.Temperature != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

type restMeter struct {
	State                           string
	Power, Energy, Voltage, Current *float64
}
type restTemp struct {
	State   string
	Celsius *float64
}
type restSwitch struct {
	State  string
	Active *bool
}
type restUnit struct {
	UID, Name, AIN, DeviceUID, UnitType string
	Interfaces                          struct {
		Meter  *restMeter  `json:"multimeterInterface"`
		Temp   *restTemp   `json:"temperatureInterface"`
		Switch *restSwitch `json:"onOffInterface"`
	}
}

func mapREST(b []byte, now time.Time) ([]sample, error) {
	var rows []restUnit
	if json.Unmarshal(b, &rows) != nil || len(rows) > 10000 {
		return nil, errors.New("invalid REST units")
	}
	out := []sample{}
	for _, d := range rows {
		id := normalize(d.UID)
		if id == "" || len(id) > 128 {
			continue
		}
		s := sample{ID: id, Name: d.Name, Observed: now, Values: map[string]any{}}
		m := d.Interfaces.Meter
		t := d.Interfaces.Temp
		sw := d.Interfaces.Switch
		if m == nil && t == nil && sw == nil {
			continue
		}
		if m != nil && m.State == "valid" {
			for _, f := range []struct {
				k   string
				v   *float64
				div float64
			}{{"power", m.Power, 1000}, {"energy", m.Energy, 1000}, {"voltage", m.Voltage, 1000}, {"current", m.Current, 1000}} {
				if f.v != nil && !math.IsInf(*f.v, 0) && !math.IsNaN(*f.v) {
					s.Values[f.k] = *f.v / f.div
				}
			}
		}
		if t != nil && t.State == "valid" && t.Celsius != nil {
			s.Values["temperature"] = *t.Celsius
		}
		if sw != nil && sw.State == "valid" && sw.Active != nil {
			s.Values["switch_state"] = *sw.Active
		}
		if len(s.Values) == 0 {
			s.Err = errors.New("unavailable REST measurement")
		}
		out = append(out, s)
	}
	return out, nil
}
func poll(ctx context.Context, c pollConfig, client *http.Client, now time.Time, sid *string) ([]sample, error) {
	for attempt := 0; attempt < 2; attempt++ {
		if !validSID(*sid) {
			s, e := login(ctx, c, client)
			if e != nil {
				return nil, e
			}
			*sid = s
		}
		var target, header string
		if c.API == "rest" {
			target = c.Endpoint + "/api/v0/smarthome/overview/units"
			header = *sid
		} else {
			q := url.Values{"switchcmd": {"getdevicelistinfos"}, "sid": {*sid}}
			target = c.Endpoint + "/webservices/homeautoswitch.lua?" + q.Encode()
		}
		b, code, e := request(ctx, client, http.MethodGet, target, "", header)
		if e != nil {
			return nil, e
		}
		if code == 401 || code == 403 || strings.TrimSpace(string(b)) == "inval" {
			*sid = ""
			continue
		}
		if code != 200 {
			return nil, errors.New("FRITZ discovery request rejected")
		}
		var samples []sample
		if c.API == "rest" {
			samples, e = mapREST(b, now)
		} else {
			samples, e = mapAHA(b, now)
		}
		if e != nil {
			return nil, e
		}
		seen := map[string]bool{}
		filtered := []sample{}
		for _, s := range samples {
			if seen[s.ID] {
				return nil, errors.New("duplicate FRITZ device identity")
			}
			seen[s.ID] = true
			if c.StaticDeviceID == "" || s.ID == c.StaticDeviceID {
				filtered = append(filtered, s)
			}
		}
		return filtered, nil
	}
	return nil, &pollError{"FRITZ session rejected", 60 * time.Second}
}
