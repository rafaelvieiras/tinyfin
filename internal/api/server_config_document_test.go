package api

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// referenceDocument decodes the reference server's own answer to
// GET /System/Configuration on a fresh install, captured with
// scripts/conformance-ref-up.sh (admin.config.R12).
func referenceDocument(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile("testdata/server_configuration_reference.json")
	if err != nil {
		t.Fatalf("reading the reference document: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decoding the reference document: %v", err)
	}
	return out
}

// TestServerConfigurationDocumentMatchesReference is admin.config.R12: every
// member the reference serves, with the reference's default.
func TestServerConfigurationDocumentMatchesReference(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestAdminUser(t, st, "docadmin", "docpass")
	tok := loginToken(t, ts.URL, user.Name, "docpass")

	code, body := doJSON(t, ts.URL, "GET", "/System/Configuration", tok, "")
	expectStatus(t, "GET /System/Configuration", code, 200, body)
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decoding the document: %v", err)
	}

	want := referenceDocument(t)
	// The members this server keeps elsewhere (admin.config.R15): the name is
	// the command-line default until one is saved, and the wizard is complete
	// because an account exists.
	want["ServerName"] = "TestServer"

	// Report a member at a time so a failure says which one moved.
	for k, wv := range want {
		gv, ok := got[k]
		if !ok {
			t.Errorf("%s: missing from the document", k)
			continue
		}
		if !reflect.DeepEqual(gv, wv) {
			t.Errorf("%s: got %#v, want %#v", k, gv, wv)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("%s: served but not in the reference document", k)
		}
	}
	if len(got) != len(want) {
		t.Errorf("document has %d members, want %d", len(got), len(want))
	}
}

// TestServerConfigurationPostReplacesDocument is admin.config.R13: a member
// left out falls back to its default, an unknown member is ignored.
func TestServerConfigurationPostReplacesDocument(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestAdminUser(t, st, "repadmin", "reppass")
	tok := loginToken(t, ts.URL, user.Name, "reppass")

	code, body := doJSON(t, ts.URL, "POST", "/System/Configuration", tok,
		`{"ServerName":"first","ActivityLogRetentionDays":7,"TrickplayOptions":{"Interval":5000}}`)
	expectStatus(t, "POST full-ish", code, 204, body)

	var doc map[string]any
	_, body = doJSON(t, ts.URL, "GET", "/System/Configuration", tok, "")
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["ActivityLogRetentionDays"] != float64(7) {
		t.Errorf("ActivityLogRetentionDays = %v, want 7", doc["ActivityLogRetentionDays"])
	}
	if doc["ServerName"] != "first" {
		t.Errorf("ServerName = %v, want first", doc["ServerName"])
	}
	tp := doc["TrickplayOptions"].(map[string]any)
	if tp["Interval"] != float64(5000) {
		t.Errorf("TrickplayOptions.Interval = %v, want 5000", tp["Interval"])
	}
	if tp["TileWidth"] != float64(10) {
		t.Errorf("TrickplayOptions.TileWidth = %v, want the default 10", tp["TileWidth"])
	}

	// A partial save drops what it does not name.
	code, body = doJSON(t, ts.URL, "POST", "/System/Configuration", tok, `{"ServerName":"second"}`)
	expectStatus(t, "POST partial", code, 204, body)
	_, body = doJSON(t, ts.URL, "GET", "/System/Configuration", tok, "")
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["ServerName"] != "second" {
		t.Errorf("ServerName = %v, want second", doc["ServerName"])
	}
	if doc["ActivityLogRetentionDays"] != float64(30) {
		t.Errorf("ActivityLogRetentionDays = %v, want the default 30", doc["ActivityLogRetentionDays"])
	}
	tp = doc["TrickplayOptions"].(map[string]any)
	if tp["Interval"] != float64(10000) {
		t.Errorf("TrickplayOptions.Interval = %v, want the default 10000", tp["Interval"])
	}

	// An empty body restores every default.
	code, body = doJSON(t, ts.URL, "POST", "/System/Configuration", tok, `{}`)
	expectStatus(t, "POST empty", code, 204, body)
	_, body = doJSON(t, ts.URL, "GET", "/System/Configuration", tok, "")
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["ServerName"] != "TestServer" {
		t.Errorf("ServerName = %v, want the command-line default", doc["ServerName"])
	}

	// An unknown member is ignored and never served back.
	code, body = doJSON(t, ts.URL, "POST", "/System/Configuration", tok,
		`{"ServerName":"third","NoSuchMember":true}`)
	expectStatus(t, "POST unknown member", code, 204, body)
	code, body = doJSON(t, ts.URL, "GET", "/System/Configuration", tok, "")
	expectStatus(t, "GET after unknown member", code, 200, body)
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["NoSuchMember"]; ok {
		t.Error("the unknown member was stored and served back")
	}
}

// TestServerConfigurationEnumValidation is admin.config.R14.
func TestServerConfigurationEnumValidation(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestAdminUser(t, st, "enumadmin", "enumpass")
	tok := loginToken(t, ts.URL, user.Name, "enumpass")

	cases := []struct {
		body string
		want int
		key  string
	}{
		{`{"ChapterImageResolution":"P1080"}`, 204, ""},
		{`{"ChapterImageResolution":"p1080"}`, 204, ""},
		{`{"ChapterImageResolution":"MatchSource"}`, 204, ""},
		{`{"ChapterImageResolution":"Full"}`, 400, "$.ChapterImageResolution"},
		{`{"ChapterImageResolution":""}`, 400, "$.ChapterImageResolution"},
		{`{"ChapterImageResolution":"Bogus"}`, 400, "$.ChapterImageResolution"},
		{`{"ChapterImageResolution":1080}`, 400, "$"},
		{`{"ImageSavingConvention":"Compatible"}`, 204, ""},
		{`{"ImageSavingConvention":"Nope"}`, 400, "$.ImageSavingConvention"},
		{`{"TrickplayOptions":{"ScanBehavior":"Blocking"}}`, 204, ""},
		{`{"TrickplayOptions":{"ScanBehavior":"Nope"}}`, 400, "$.TrickplayOptions.ScanBehavior"},
		{`{"TrickplayOptions":{"ProcessPriority":"High"}}`, 204, ""},
		{`{"TrickplayOptions":{"ProcessPriority":"Idle"}}`, 204, ""},
		{`{"TrickplayOptions":{"ProcessPriority":"Low"}}`, 400, "$.TrickplayOptions.ProcessPriority"},
	}
	for _, tc := range cases {
		code, body := doJSON(t, ts.URL, "POST", "/System/Configuration", tok, tc.body)
		if code != tc.want {
			t.Errorf("%s: status %d, want %d (body %q)", tc.body, code, tc.want, body)
			continue
		}
		if tc.key == "" {
			continue
		}
		var problem struct {
			Status int                 `json:"status"`
			Errors map[string][]string `json:"errors"`
		}
		if err := json.Unmarshal([]byte(body), &problem); err != nil {
			t.Errorf("%s: body is not a problem document: %v", tc.body, err)
			continue
		}
		if problem.Status != 400 || len(problem.Errors[tc.key]) == 0 {
			t.Errorf("%s: problem document does not name %s: %q", tc.body, tc.key, body)
		}
	}

	// A refused save leaves the document alone.
	code, body := doJSON(t, ts.URL, "POST", "/System/Configuration", tok,
		`{"ImageSavingConvention":"Compatible","ChapterImageResolution":"P720"}`)
	expectStatus(t, "POST accepted", code, 204, body)
	code, body = doJSON(t, ts.URL, "POST", "/System/Configuration", tok,
		`{"ImageSavingConvention":"Nope","ChapterImageResolution":"P144"}`)
	expectStatus(t, "POST refused", code, 400, body)
	code, body = doJSON(t, ts.URL, "GET", "/System/Configuration", tok, "")
	expectStatus(t, "GET", code, 200, body)
	var doc map[string]any
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["ImageSavingConvention"] != "Compatible" {
		t.Errorf("ImageSavingConvention = %v, want the last accepted value", doc["ImageSavingConvention"])
	}
	if doc["ChapterImageResolution"] != "P720" {
		t.Errorf("ChapterImageResolution = %v, want the last accepted value", doc["ChapterImageResolution"])
	}
}

// TestServerConfigurationPostSyncsSettings is admin.config.R15: a saved
// document moves the routes that read the same members.
func TestServerConfigurationPostSyncsSettings(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestAdminUser(t, st, "syncadmin", "syncpass")
	tok := loginToken(t, ts.URL, user.Name, "syncpass")

	code, body := doJSON(t, ts.URL, "POST", "/System/Configuration", tok,
		`{"ServerName":"Saved Name","QuickConnectAvailable":false,"UICulture":"pt-BR","MetadataCountryCode":"BR","PreferredMetadataLanguage":"pt"}`)
	expectStatus(t, "POST", code, 204, body)

	code, body = doJSON(t, ts.URL, "GET", "/System/Info", tok, "")
	expectStatus(t, "GET /System/Info", code, 200, body)
	var info map[string]any
	if err := json.Unmarshal([]byte(body), &info); err != nil {
		t.Fatal(err)
	}
	if info["ServerName"] != "Saved Name" {
		t.Errorf("/System/Info ServerName = %v", info["ServerName"])
	}

	code, body = doJSON(t, ts.URL, "GET", "/QuickConnect/Enabled", tok, "")
	expectStatus(t, "GET /QuickConnect/Enabled", code, 200, body)
	if strings.TrimSpace(body) != "false" {
		t.Errorf("/QuickConnect/Enabled = %q, want false", body)
	}

	// The document reports back what the wizard's settings hold.
	code, body = doJSON(t, ts.URL, "GET", "/System/Configuration", tok, "")
	expectStatus(t, "GET", code, 200, body)
	var doc map[string]any
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["UICulture"] != "pt-BR" || doc["MetadataCountryCode"] != "BR" || doc["PreferredMetadataLanguage"] != "pt" {
		t.Errorf("document does not report the saved values: %v %v %v",
			doc["UICulture"], doc["MetadataCountryCode"], doc["PreferredMetadataLanguage"])
	}
	if doc["QuickConnectAvailable"] != false {
		t.Errorf("QuickConnectAvailable = %v, want false", doc["QuickConnectAvailable"])
	}
}

// TestServerConfigurationWizardMembersAreDerived is admin.config.R15: the
// wizard members are answered from the wizard state, not from the document.
func TestServerConfigurationWizardMembersAreDerived(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestAdminUser(t, st, "wizadmin", "wizpass")
	tok := loginToken(t, ts.URL, user.Name, "wizpass")

	code, body := doJSON(t, ts.URL, "POST", "/System/Configuration", tok,
		`{"IsStartupWizardCompleted":false,"IsPortAuthorized":false}`)
	expectStatus(t, "POST", code, 204, body)
	code, body = doJSON(t, ts.URL, "GET", "/System/Configuration", tok, "")
	expectStatus(t, "GET", code, 200, body)
	var doc map[string]any
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["IsStartupWizardCompleted"] != true {
		t.Error("IsStartupWizardCompleted follows the save instead of the wizard state")
	}
	if doc["IsPortAuthorized"] != true {
		t.Error("IsPortAuthorized is not reported as true")
	}
}
