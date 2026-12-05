package terminal

import (
	"bytes"
	"testing"
)

func TestFrameRoundTrip(t *testing.T) {
	original := Frame{Type: FrameOutput, SessionID: "session_001", Sequence: 42, Payload: []byte{0, 1, 2, 0xff}}
	encoded, err := EncodeFrame(original)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeFrame(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Type != original.Type || decoded.SessionID != original.SessionID || decoded.Sequence != original.Sequence || !bytes.Equal(decoded.Payload, original.Payload) {
		t.Fatalf("decoded frame = %+v", decoded)
	}
}

func TestFrameRejectsMalformedData(t *testing.T) {
	valid, err := EncodeFrame(Frame{Type: FrameOutput, SessionID: "session_001", Sequence: 1, Payload: []byte("ok")})
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string][]byte{
		"truncated":     valid[:10],
		"magic":         append([]byte{0, 0}, valid[2:]...),
		"version":       append([]byte{valid[0], valid[1], 2}, valid[3:]...),
		"flags":         append(valid[:4], append([]byte{1}, valid[5:]...)...),
		"reserved":      append(valid[:6], append([]byte{1}, valid[7:]...)...),
		"trailing":      append(append([]byte(nil), valid...), 0),
		"short_payload": valid[:len(valid)-1],
		"empty_session": func() []byte { data := append([]byte(nil), valid...); data[5] = 0; return data }(),
		"zero_output_sequence": func() []byte {
			data := append([]byte(nil), valid...)
			for i := 8; i < 16; i++ {
				data[i] = 0
			}
			return data
		}(),
	}
	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeFrame(data); err == nil {
				t.Fatal("malformed frame was accepted")
			}
		})
	}
}

func TestFrameLimitsAndSequences(t *testing.T) {
	if _, err := EncodeFrame(Frame{Type: FrameInput, SessionID: "s", Sequence: 1}); err == nil {
		t.Fatal("input with sequence was accepted")
	}
	if _, err := EncodeFrame(Frame{Type: FrameOutput, SessionID: "s", Sequence: 1, Payload: make([]byte, MaxPayloadSize+1)}); err == nil {
		t.Fatal("oversized payload was accepted")
	}
	if _, err := EncodeFrame(Frame{Type: FrameOutput, SessionID: string(bytes.Repeat([]byte{'s'}, MaxSessionIDSize+1)), Sequence: 1}); err == nil {
		t.Fatal("oversized session id was accepted")
	}
}
