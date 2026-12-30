package api

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"net/http"
	"testing"

	"github.com/aradgate/aradgate/internal/launcher"
)

func TestLauncherBackground(t *testing.T) {
	const manage, public = "/api/v1/ops/launcher/background", "/api/v1/gateway/background"
	e := newEnv(t, nil)
	e.setup()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 520, 484))); err != nil {
		t.Fatal(err)
	}
	published := func() any {
		return e.call(anon, "GET", "/api/v1/gateway/config", nil, 200)["background_sha256"]
	}

	if got := e.call(anon, "GET", public, nil, 404); got["code"] != "BACKGROUND_NOT_SET" || published() != "" {
		t.Fatalf("%v, %v", got, published())
	}
	e.call(anon, "PUT", manage, buf.String(), 401)
	tok, _ := e.token("ops:pvf")
	e.call(anon, "PUT", manage, buf.String(), 403, "Authorization", "Bearer "+tok)

	got := e.call(e.admin, "PUT", manage, buf.String(), 200)
	sha := got["background_sha256"]
	if sha == "" || sha != published() || got["width"] != 520.0 || got["height"] != 484.0 {
		t.Fatalf("%v", got)
	}
	e.call(e.admin, "PUT", manage, "not an image", 400)
	e.call(e.admin, "PUT", manage, string(make([]byte, launcher.MaxBackgroundBytes+1)), 413)

	resp := e.request(anon, "GET", public, nil)
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" || !bytes.Equal(body, buf.Bytes()) {
		t.Fatalf("%d %v %d bytes, %v", resp.StatusCode, resp.Header, len(body), err)
	}

	e.call(anon, "DELETE", manage, nil, 401)
	e.call(e.admin, "DELETE", manage, nil, 200)
	e.call(anon, "GET", public, nil, 404)
	if published() != "" {
		t.Fatal(published())
	}
}
