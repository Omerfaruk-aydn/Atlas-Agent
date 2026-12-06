package autopsy

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseIncidentGoStack(t *testing.T) {
	t.Parallel()

	raw := `2026-04-01T12:00:00Z panic: runtime error: invalid memory address or nil pointer dereference
[signal SIGSEGV: segmentation violation code=0x1 addr=0x0 pc=0x7f1234]

goroutine 42 [running]:
github.com/acme/app/internal/billing.(*Invoice).Total(0x0)
	/app/internal/billing/invoice.go:88 +0x1a
github.com/acme/app/internal/api.HandleCheckout({0x10, 0x20})
	/app/internal/api/checkout.go:41 +0x9c`

	inc := ParseIncident(raw)
	require.Equal(t, FormatGoStack, inc.Format)
	require.False(t, inc.Flagged)
	require.Equal(t, "runtime error: nil pointer dereference", inc.ErrorType)
	require.Contains(t, inc.Message, "nil pointer dereference")
	require.Len(t, inc.Frames, 2)
	require.Equal(t, "/app/internal/billing/invoice.go", inc.Frames[0].File)
	require.Equal(t, 88, inc.Frames[0].Line)
	require.Contains(t, inc.Frames[0].Function, "Total")
	require.Len(t, inc.Timestamps, 1)
}

func TestParseIncidentPythonTraceback(t *testing.T) {
	t.Parallel()

	raw := `Traceback (most recent call last):
  File "/srv/app/api/views.py", line 14, in create_order
    return charge_card(user, total)
  File "/srv/app/billing/charge.py", line 52, in charge_card
    return amount / count
ZeroDivisionError: division by zero`

	inc := ParseIncident(raw)
	require.Equal(t, FormatPythonTrace, inc.Format)
	require.False(t, inc.Flagged)
	require.Equal(t, "ZeroDivisionError", inc.ErrorType)
	require.Equal(t, "division by zero", inc.Message)
	require.Len(t, inc.Frames, 2)
	// Reversed to top-of-stack first.
	require.Equal(t, "/srv/app/billing/charge.py", inc.Frames[0].File)
	require.Equal(t, 52, inc.Frames[0].Line)
	require.Equal(t, "charge_card", inc.Frames[0].Function)
}

func TestParseIncidentJSStack(t *testing.T) {
	t.Parallel()

	raw := `TypeError: Cannot read properties of undefined (reading 'id')
    at renderProfile (/workspace/web/src/profile.ts:27:19)
    at /workspace/web/src/app.ts:104:5`

	inc := ParseIncident(raw)
	require.Equal(t, FormatJSStack, inc.Format)
	require.False(t, inc.Flagged)
	require.Equal(t, "TypeError", inc.ErrorType)
	require.Contains(t, inc.Message, "undefined")
	require.Len(t, inc.Frames, 2)
	require.Equal(t, "renderProfile", inc.Frames[0].Function)
	require.Equal(t, "/workspace/web/src/profile.ts", inc.Frames[0].File)
	require.Equal(t, 27, inc.Frames[0].Line)
	require.Equal(t, 19, inc.Frames[0].Column)
}

func TestParseIncidentJavaStack(t *testing.T) {
	t.Parallel()

	raw := `java.lang.RuntimeException: checkout failed
	at com.acme.api.CheckoutController.submit(CheckoutController.java:91)
Caused by: java.lang.NullPointerException: taxRate was null
	at com.acme.billing.TaxCalculator.compute(TaxCalculator.java:33)
	at com.acme.api.CheckoutController.submit(CheckoutController.java:87)`

	inc := ParseIncident(raw)
	require.Equal(t, FormatJavaStack, inc.Format)
	require.False(t, inc.Flagged)
	require.Equal(t, "java.lang.NullPointerException", inc.ErrorType)
	require.Equal(t, "taxRate was null", inc.Message)
	require.GreaterOrEqual(t, len(inc.Frames), 2)
	require.Equal(t, "com/acme/api/CheckoutController.java", inc.Frames[0].File)
	require.Equal(t, 91, inc.Frames[0].Line)
}

func TestParseIncidentStructuredJSONLog(t *testing.T) {
	t.Parallel()

	raw := `{
  "timestamp": "2026-04-02T15:30:00Z",
  "level": "error",
  "service": "checkout-api",
  "env": "prod",
  "msg": "request failed",
  "error": "ValueError: negative quantity",
  "stack": "Traceback (most recent call last):\n  File \"/app/orders/cart.py\", line 19, in add_item\n    raise ValueError('negative quantity')\nValueError: negative quantity"
}`

	inc := ParseIncident(raw)
	require.Equal(t, FormatJSONLog, inc.Format)
	require.False(t, inc.Flagged)
	require.Equal(t, "ValueError", inc.ErrorType)
	require.Equal(t, "checkout-api", inc.Environment["service"])
	require.Equal(t, "prod", inc.Environment["env"])
	require.Len(t, inc.Timestamps, 1)
	require.Len(t, inc.Frames, 1)
	require.Equal(t, "/app/orders/cart.py", inc.Frames[0].File)
}

func TestParseIncidentSentryEvent(t *testing.T) {
	t.Parallel()

	raw := `{
  "event_id": "abc123",
  "platform": "python",
  "environment": "production",
  "release": "v2.4.1",
  "timestamp": "2026-04-03T10:15:00Z",
  "tags": {"region": "eu-west-1"},
  "request": {"method": "POST", "url": "https://api.example.com/v1/orders", "data": "{\"qty\":0}"},
  "exception": {
    "values": [
      {
        "type": "KeyError",
        "value": "'customer_id'",
        "stacktrace": {
          "frames": [
            {"filename": "api/router.py", "function": "dispatch", "lineno": 12},
            {"filename": "api/orders.py", "function": "create", "lineno": 77}
          ]
        }
      }
    ]
  }
}`

	inc := ParseIncident(raw)
	require.Equal(t, FormatSentryEvent, inc.Format)
	require.False(t, inc.Flagged)
	require.Equal(t, "KeyError", inc.ErrorType)
	require.Equal(t, "'customer_id'", inc.Message)
	require.Equal(t, "production", inc.Environment["environment"])
	require.Equal(t, "eu-west-1", inc.Environment["tag.region"])
	require.NotNil(t, inc.Request)
	require.Equal(t, "POST", inc.Request.Method)
	require.Len(t, inc.Frames, 2)
	// Reversed so innermost frame is first.
	require.Equal(t, "api/orders.py", inc.Frames[0].File)
	require.Equal(t, 77, inc.Frames[0].Line)
}

func TestParseIncidentHAR(t *testing.T) {
	t.Parallel()

	raw := `{
  "log": {
    "version": "1.2",
    "creator": {"name": "WebInspector"},
    "entries": [
      {
        "startedDateTime": "2026-04-04T08:00:00Z",
        "request": {"method": "GET", "url": "https://example.com/health"},
        "response": {"status": 200, "statusText": "OK"}
      },
      {
        "startedDateTime": "2026-04-04T08:00:05Z",
        "request": {
          "method": "POST",
          "url": "https://example.com/api/pay?currency=USD",
          "headers": [{"name": "Content-Type", "value": "application/json"}],
          "postData": {"text": "{\"amount\":-5}"}
        },
        "response": {
          "status": 500,
          "statusText": "Internal Server Error",
          "content": {"text": "internal error"}
        }
      }
    ]
  }
}`

	inc := ParseIncident(raw)
	require.Equal(t, FormatHAR, inc.Format)
	require.False(t, inc.Flagged)
	require.Equal(t, "HTTP_500", inc.ErrorType)
	require.NotNil(t, inc.Request)
	require.Equal(t, "POST", inc.Request.Method)
	require.Equal(t, 500, inc.Request.ResponseStatus)
	require.Equal(t, "USD", inc.Request.Query["currency"])
	require.Equal(t, `{"amount":-5}`, inc.Request.Body)
	require.Len(t, inc.Timestamps, 1)
}

func TestParseIncidentUnknownFormatIsFlaggedNeverGuessed(t *testing.T) {
	t.Parallel()

	raw := "Something weird happened in prod around lunch time, customer saw a spinner."
	inc := ParseIncident(raw)
	require.Equal(t, FormatUnknown, inc.Format)
	require.True(t, inc.Flagged)
	require.Equal(t, raw, inc.Raw)
	require.NotEmpty(t, inc.ParseWarnings)
	require.Empty(t, inc.Frames)
}
