package redact

import (
	"net/url"
	"strings"
	"testing"
)

func TestBody_RedactsKnownSecrets(t *testing.T) {
	in := []byte(`{"config":{"bucket":"b","access_key_id":"AKIAEXAMPLE","secret_access_key":"SUPERSECRET"},"name":"src"}`)
	out := Body(in)
	for _, leak := range []string{"AKIAEXAMPLE", "SUPERSECRET"} {
		if strings.Contains(out, leak) {
			t.Fatalf("secret %q leaked in verbose body: %s", leak, out)
		}
	}
	if !strings.Contains(out, Marker) {
		t.Fatalf("expected redaction marker, got: %s", out)
	}
	if !strings.Contains(out, `"bucket":"b"`) {
		t.Fatalf("non-sensitive field was dropped: %s", out)
	}
}

func TestBody_NonJSONFallback(t *testing.T) {
	out := Body([]byte(`form: "client_secret":"hunter2" trailing`))
	if strings.Contains(out, "hunter2") {
		t.Fatalf("secret leaked via non-JSON path: %s", out)
	}
}

func TestBody_RedactsSecretKey(t *testing.T) {
	for _, in := range []string{
		`{"attributes":{"name":"hook","secret_key":"hunter2"}}`,
		`{"attributes":{"name":"hook","Secret_Key":"hunter2"}}`,
		`cut off: {"name":"hook","secret_key": "hunter2"`,
	} {
		out := Body([]byte(in))
		if strings.Contains(out, "hunter2") || !strings.Contains(out, Marker) || !strings.Contains(out, `"name":"hook"`) {
			t.Errorf("Body(%s) = %s", in, out)
		}
	}
}

// TestBody_RedactsEmailAndPhonePII covers the PII path: a GDPR/profile body
// carries email + phone in VALUES (not credential keys); both must be masked.
func TestBody_RedactsEmailAndPhonePII(t *testing.T) {
	in := []byte(`{"data":{"attributes":{"email":"jane.doe@example.com","phone_number":"+393331234567","first_name":"Jane"}}}`)
	out := Body(in)
	for _, leak := range []string{"jane.doe@example.com", "+393331234567"} {
		if strings.Contains(out, leak) {
			t.Fatalf("PII %q leaked in verbose body: %s", leak, out)
		}
	}
	if !strings.Contains(out, Marker) {
		t.Fatalf("expected redaction marker, got: %s", out)
	}
}

// TestBody_MasksEmbeddedPII catches PII embedded in a free-text value under a
// non-PII key (e.g. a note), via the email/phone regex catch-all.
func TestBody_MasksEmbeddedPII(t *testing.T) {
	out := Body([]byte(`{"note":"reach jane.doe@example.com or +12025550123"}`))
	if strings.Contains(out, "jane.doe@example.com") || strings.Contains(out, "+12025550123") {
		t.Fatalf("embedded PII leaked: %s", out)
	}
}

func TestURL_MasksEmailPII(t *testing.T) {
	in := `https://a.klaviyo.com/api/profiles/?filter=equals(email,"jane.doe@example.com")`
	out := URL(in)
	if strings.Contains(out, "jane.doe@example.com") {
		t.Fatalf("email PII leaked in verbose URL: %s", out)
	}
	if !strings.HasPrefix(out, "https://a.klaviyo.com/api/profiles/?") {
		t.Fatalf("path was mangled: %s", out)
	}
}

func TestToken_Preview(t *testing.T) {
	if got := Token("eyJhbG12345678c2ub"); strings.Contains(got, "12345678") {
		t.Fatalf("token middle leaked: %s", got)
	}
	if Token("") != "" {
		t.Fatal("empty token should yield empty preview")
	}
}

func TestURL_MasksPercentEncodedPII(t *testing.T) {
	q := url.Values{"filter": {`equals(email,"x+tag@y.com")`}, "page[size]": {"20"}, "tel": {"+393331234567"}}
	got := URL("https://a.example/api/profiles?" + q.Encode())
	for _, leak := range []string{"y.com", "tag", "393331234567"} {
		if strings.Contains(got, leak) {
			t.Errorf("URL() = %q still holds %q", got, leak)
		}
	}
	for _, keep := range []string{"filter=equals%28email%2C%22" + Marker + "%22%29", "page%5Bsize%5D=20", "tel=" + Marker} {
		if !strings.Contains(got, keep) {
			t.Errorf("URL() = %q, want it to hold %q", got, keep)
		}
	}
}

func TestURL_MasksEncodedPIINextToInvalidEscape(t *testing.T) {
	got := URL("https://a.example/p?q=100%zz,x%40y.com,%2B393331234567")
	if strings.Contains(got, "y.com") || strings.Contains(got, "393331234567") {
		t.Errorf("URL() = %q leaks PII", got)
	}
}

func TestURL_LeavesCleanQueryUntouched(t *testing.T) {
	raw := "https://a.example/x%40y.com?a=1&b=c%20d&b=%7Bz%7D&flag"
	if got := URL(raw); got != raw {
		t.Errorf("URL() = %q, want it unchanged", got)
	}
}
