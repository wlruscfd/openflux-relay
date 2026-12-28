package relay

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dop251/goja"

	"github.com/wlruscfd/openflux-relay/internal/openflux/transport/script"
)

// TestEmbeddedBitrixCallInbound exercises the signed bitrix-call package in a
// Goja runtime where the browser-global `self` is absent (as in the Relay
// script host). It covers the production open/join/socket/write/flush/close
// path plus raw and gzip inbound bus messages, deduplication and own-sid
// filtering. All network hosts are in-process mocks.
func TestEmbeddedBitrixCallInbound(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	path := filepath.Join(t.TempDir(), "bitrix-call.flux")
	if err := os.WriteFile(path, embeddedScriptPackages["bitrix-call"], 0o600); err != nil {
		t.Fatal(err)
	}
	pub, err := script.DecodePublicKeyHex(script.OfficialKeyHex)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := script.LoadSignedPackage(path, pub)
	if err != nil {
		t.Fatalf("signature: %v", err)
	}
	if pkg.Manifest.EffectiveID() != "bitrix-call" || pkg.Manifest.Version != "1.5.4" {
		t.Fatalf("manifest: %+v", pkg.Manifest)
	}
	if err := runBitrixCallInboundScenario(t, pkg.Script); err != nil {
		t.Fatal(err)
	}
}

func bitrixCallBytesArg(vm *goja.Runtime, v goja.Value) ([]byte, error) {
	var b []byte
	if err := vm.ExportTo(v, &b); err != nil {
		return nil, fmt.Errorf("expected bytes: %w", err)
	}
	return b, nil
}

func runBitrixCallInboundScenario(t *testing.T, src []byte) error {
	t.Helper()
	vm := goja.New()
	if got, err := vm.RunString("typeof self"); err != nil || got.String() != "undefined" {
		t.Fatalf("global self must be absent: %v err=%v", got, err)
	}

	var emitted [][]byte
	var states []string
	var sent []string
	var socket *goja.Object
	var socketClosed bool
	var joinCalls int
	var timerSeq int

	b64 := vm.NewObject()
	_ = b64.Set("encode", func(call goja.FunctionCall) goja.Value {
		b, err := bitrixCallBytesArg(vm, call.Argument(0))
		if err != nil {
			panic(vm.NewTypeError(err.Error()))
		}
		return vm.ToValue(base64.StdEncoding.EncodeToString(b))
	})
	_ = b64.Set("decode", func(call goja.FunctionCall) goja.Value {
		b, err := base64.StdEncoding.DecodeString(call.Argument(0).String())
		if err != nil {
			panic(vm.NewTypeError(err.Error()))
		}
		return vm.ToValue(vm.NewArrayBuffer(b))
	})
	vm.Set("base64", b64)

	textObj := vm.NewObject()
	_ = textObj.Set("decode", func(call goja.FunctionCall) goja.Value {
		b, err := bitrixCallBytesArg(vm, call.Argument(0))
		if err != nil {
			panic(vm.NewTypeError(err.Error()))
		}
		return vm.ToValue(string(b))
	})
	_ = textObj.Set("encode", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(vm.NewArrayBuffer([]byte(call.Argument(0).String())))
	})
	vm.Set("text", textObj)

	gz := vm.NewObject()
	_ = gz.Set("compress", func(call goja.FunctionCall) goja.Value {
		b, err := bitrixCallBytesArg(vm, call.Argument(0))
		if err != nil {
			panic(vm.NewTypeError(err.Error()))
		}
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		_, _ = w.Write(b)
		_ = w.Close()
		return vm.ToValue(vm.NewArrayBuffer(buf.Bytes()))
	})
	_ = gz.Set("decompress", func(call goja.FunctionCall) goja.Value {
		b, err := bitrixCallBytesArg(vm, call.Argument(0))
		if err != nil {
			panic(vm.NewTypeError(err.Error()))
		}
		r, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			panic(vm.NewTypeError(err.Error()))
		}
		out, err := io.ReadAll(r)
		if err != nil {
			panic(vm.NewTypeError(err.Error()))
		}
		return vm.ToValue(vm.NewArrayBuffer(out))
	})
	vm.Set("gzip", gz)

	vm.Set("setState", func(call goja.FunctionCall) goja.Value {
		state := call.Argument(0).String()
		states = append(states, state)
		return goja.Undefined()
	})
	vm.Set("emit", func(call goja.FunctionCall) goja.Value {
		b, err := bitrixCallBytesArg(vm, call.Argument(0))
		if err != nil {
			panic(vm.NewTypeError(err.Error()))
		}
		emitted = append(emitted, append([]byte(nil), b...))
		return goja.Undefined()
	})
	vm.Set("registerCarrierHost", func(call goja.FunctionCall) goja.Value { return goja.Undefined() })

	httpObj := vm.NewObject()
	_ = httpObj.Set("fetch", func(call goja.FunctionCall) goja.Value {
		req := call.Argument(0).ToObject(vm)
		u := req.Get("url").String()
		res := vm.NewObject()
		if strings.Contains(u, "/v2/join") {
			joinCalls++
			_ = res.Set("status", 200)
			_ = res.Set("body", `{"result":{"mediaServerUrl":"wss://media.example/ws","roomData":"room-data"}}`)
			return res
		}
		_ = res.Set("status", 404)
		_ = res.Set("body", "{}")
		return res
	})
	vm.Set("http", httpObj)

	wsObj := vm.NewObject()
	_ = wsObj.Set("open", func(call goja.FunctionCall) goja.Value {
		sock := vm.NewObject()
		_ = sock.Set("send", func(sendCall goja.FunctionCall) goja.Value {
			sent = append(sent, sendCall.Argument(0).String())
			return goja.Undefined()
		})
		_ = sock.Set("close", func(goja.FunctionCall) goja.Value {
			socketClosed = true
			return goja.Undefined()
		})
		_ = sock.Set("onmessage", goja.Null())
		_ = sock.Set("onclose", goja.Null())
		socket = sock
		return sock
	})
	vm.Set("ws", wsObj)

	webrtcObj := vm.NewObject()
	_ = webrtcObj.Set("newPeerConnection", func(call goja.FunctionCall) goja.Value {
		pc := vm.NewObject()
		_ = pc.Set("close", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
		_ = pc.Set("createDataChannel", func(goja.FunctionCall) goja.Value { return vm.NewObject() })
		_ = pc.Set("addIceCandidate", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
		_ = pc.Set("setRemoteDescription", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
		_ = pc.Set("createAnswer", func(goja.FunctionCall) goja.Value { return vm.ToValue("answer") })
		_ = pc.Set("setLocalDescription", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
		return pc
	})
	vm.Set("webrtc", webrtcObj)

	vm.Set("setTimeout", func(call goja.FunctionCall) goja.Value {
		fn, ok := goja.AssertFunction(call.Argument(0))
		if ok {
			if _, err := fn(goja.Undefined()); err != nil {
				panic(err)
			}
		}
		timerSeq++
		return vm.ToValue(timerSeq)
	})
	vm.Set("setInterval", func(call goja.FunctionCall) goja.Value {
		timerSeq++
		return vm.ToValue(timerSeq)
	})
	vm.Set("clearTimeout", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	vm.Set("clearInterval", func(goja.FunctionCall) goja.Value { return goja.Undefined() })

	if _, err := vm.RunString(string(src)); err != nil {
		return fmt.Errorf("eval: %w", err)
	}
	transportVal, err := vm.RunString("Transport")
	if err != nil {
		return err
	}
	transport := transportVal.ToObject(vm)
	infoVal, err := vm.RunString("JSON.stringify(Transport.info())")
	if err != nil {
		return err
	}
	var info struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal([]byte(infoVal.String()), &info); err != nil {
		return fmt.Errorf("info: %w", err)
	}
	if info.Name != "bitrix-call" {
		return fmt.Errorf("unexpected info: %+v", info)
	}

	makeJwt := func(payload string) string {
		return "h." + base64.StdEncoding.EncodeToString([]byte(payload)) + ".s"
	}
	userToken := makeJwt(`{"id":"u1","chatId":"42"}`)
	callToken := makeJwt(`{"id":"c1","chatId":"42"}`)
	cfgJSON, _ := json.Marshal(map[string]interface{}{
		"url": "https://portal.example/video/1",
		"params": map[string]interface{}{
			"url":     "https://portal.example/video/1",
			"tokens":  userToken + "|" + callToken,
			"chunkMs": 20,
		},
	})
	if _, err := vm.RunString("Transport.open(" + string(cfgJSON) + ")"); err != nil {
		return fmt.Errorf("open: %w", err)
	}
	if socket == nil {
		return fmt.Errorf("socket was not opened; states=%v", states)
	}
	onMessage := socket.Get("onmessage")
	msgFn, ok := goja.AssertFunction(onMessage)
	if !ok {
		return fmt.Errorf("socket.onmessage is not set")
	}
	if _, err := msgFn(socket, vm.ToValue(`{"joinResponse":{"localParticipant":{"sid":"S1"},"iceServers":[]}}`)); err != nil {
		return fmt.Errorf("joinResponse: %w", err)
	}
	if len(states) == 0 || states[len(states)-1] != "connected" {
		return fmt.Errorf("not connected; states=%v", states)
	}

	outbound := make([]byte, 2500)
	for i := range outbound {
		outbound[i] = byte(i)
	}
	writeFn, ok := goja.AssertFunction(transport.Get("write"))
	if !ok {
		return fmt.Errorf("write is not a function")
	}
	if _, err := writeFn(transport, vm.ToValue(vm.NewArrayBuffer(outbound))); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	flushFn, ok := goja.AssertFunction(transport.Get("_flush"))
	if !ok {
		return fmt.Errorf("_flush is not a function")
	}
	if _, err := flushFn(transport); err != nil {
		return fmt.Errorf("flush 1: %w", err)
	}
	if _, err := flushFn(transport); err != nil {
		return fmt.Errorf("flush 2: %w", err)
	}
	var frames [][]byte
	for _, raw := range sent {
		var outer struct {
			SendMessage struct {
				Message string `json:"message"`
			} `json:"sendMessage"`
		}
		if json.Unmarshal([]byte(raw), &outer) != nil {
			continue
		}
		var inner struct {
			EventName string `json:"eventName"`
			SID       string `json:"sid"`
			D         string `json:"d"`
		}
		if json.Unmarshal([]byte(outer.SendMessage.Message), &inner) != nil {
			continue
		}
		if inner.EventName == "Call::openflux" && inner.SID == "S1" {
			b, err := base64.StdEncoding.DecodeString(inner.D)
			if err != nil {
				return err
			}
			frames = append(frames, b)
		}
	}
	if len(frames) != 2 || len(frames[0]) != 2000 || len(frames[1]) != 500 || !bytes.Equal(append(append([]byte{}, frames[0]...), frames[1]...), outbound) {
		return fmt.Errorf("outbound frames = %v", func() []int {
			n := make([]int, len(frames))
			for i := range frames {
				n[i] = len(frames[i])
			}
			return n
		}())
	}

	busMessage := func(sid string, seq int, z int, data []byte) string {
		inner, _ := json.Marshal(map[string]interface{}{
			"eventName": "Call::openflux",
			"sid":       sid,
			"seq":       seq,
			"z":         z,
			"d":         base64.StdEncoding.EncodeToString(data),
		})
		outer, _ := json.Marshal(map[string]interface{}{"newMessage": map[string]interface{}{"message": string(inner)}})
		return string(outer)
	}
	inbound := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	if _, err := msgFn(socket, vm.ToValue(busMessage("S2", 1, 0, inbound))); err != nil {
		return fmt.Errorf("inbound raw: %w", err)
	}
	if len(emitted) != 1 || !bytes.Equal(emitted[0], inbound) {
		return fmt.Errorf("raw emit mismatch: %d %v", len(emitted), emitted)
	}
	if got := transport.Get("_emittedBytes").ToInteger(); got != 10 {
		return fmt.Errorf("_emittedBytes after raw = %d", got)
	}
	if _, err := msgFn(socket, vm.ToValue(busMessage("S2", 1, 0, inbound))); err != nil {
		return fmt.Errorf("inbound duplicate: %w", err)
	}
	if len(emitted) != 1 || transport.Get("_emittedBytes").ToInteger() != 10 {
		return fmt.Errorf("duplicate accepted: emitted=%d bytes=%d", len(emitted), transport.Get("_emittedBytes").ToInteger())
	}
	otherPayload := []byte("same seq other sid")
	if _, err := msgFn(socket, vm.ToValue(busMessage("S3", 1, 0, otherPayload))); err != nil {
		return fmt.Errorf("inbound other sid: %w", err)
	}
	if len(emitted) != 2 || !bytes.Equal(emitted[1], otherPayload) {
		return fmt.Errorf("other sid not emitted")
	}
	compressedPayload := []byte("compressed inbound payload: 0123456789 abcdefghijklmnopqrstuvwxyz")
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	_, _ = gw.Write(compressedPayload)
	_ = gw.Close()
	compressed := gzBuf.Bytes()
	if _, err := msgFn(socket, vm.ToValue(busMessage("S2", 2, 1, compressed))); err != nil {
		return fmt.Errorf("inbound gzip: %w", err)
	}
	if len(emitted) != 3 || !bytes.Equal(emitted[2], compressedPayload) {
		return fmt.Errorf("gzip emit mismatch")
	}
	wantBytes := int64(10 + len(otherPayload) + len(compressed))
	if got := transport.Get("_emittedBytes").ToInteger(); got != wantBytes {
		return fmt.Errorf("_emittedBytes = %d want %d", got, wantBytes)
	}
	beforeOwn := len(emitted)
	if _, err := msgFn(socket, vm.ToValue(busMessage("S1", 9, 0, []byte("own sid")))); err != nil {
		return fmt.Errorf("own sid: %w", err)
	}
	if len(emitted) != beforeOwn {
		return fmt.Errorf("own sid accepted")
	}
	t.Logf("bitrix-call %s inbound PASS: emitted=%d _emittedBytes=%d raw=10 gzip=%d->%d outbound=2000+500 otherSID=%d states=%v",
		info.Version, len(emitted), transport.Get("_emittedBytes").ToInteger(), len(compressed), len(compressedPayload), len(otherPayload), states)
	if fn, ok := goja.AssertFunction(transport.Get("close")); ok {
		if _, err := fn(transport); err != nil {
			return fmt.Errorf("close: %w", err)
		}
	}
	if !socketClosed {
		return fmt.Errorf("socket not closed")
	}
	return nil
}
