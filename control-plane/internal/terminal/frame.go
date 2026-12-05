package terminal

import (
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf8"
)

const (
	HeaderSize       = 20
	MaxPayloadSize   = 64 * 1024
	MaxSessionIDSize = 255
	MaxFrameSize     = HeaderSize + MaxSessionIDSize + MaxPayloadSize
)

type FrameType byte

const (
	FrameInput  FrameType = 0x01
	FrameOutput FrameType = 0x02
)

type Frame struct {
	Type      FrameType
	SessionID string
	Sequence  uint64
	Payload   []byte
}

func EncodeFrame(frame Frame) ([]byte, error) {
	if err := validateFrame(frame); err != nil {
		return nil, err
	}
	sessionID := []byte(frame.SessionID)
	encoded := make([]byte, HeaderSize+len(sessionID)+len(frame.Payload))
	encoded[0], encoded[1], encoded[2], encoded[3] = 0x52, 0x43, 0x01, byte(frame.Type)
	encoded[5] = byte(len(sessionID))
	binary.BigEndian.PutUint64(encoded[8:16], frame.Sequence)
	binary.BigEndian.PutUint32(encoded[16:20], uint32(len(frame.Payload)))
	copy(encoded[HeaderSize:], sessionID)
	copy(encoded[HeaderSize+len(sessionID):], frame.Payload)
	return encoded, nil
}

func DecodeFrame(encoded []byte) (Frame, error) {
	if len(encoded) < HeaderSize {
		return Frame{}, errors.New("terminal frame is truncated")
	}
	if encoded[0] != 0x52 || encoded[1] != 0x43 {
		return Frame{}, errors.New("invalid terminal frame magic")
	}
	if encoded[2] != 0x01 {
		return Frame{}, fmt.Errorf("unsupported terminal frame version %d", encoded[2])
	}
	if encoded[4] != 0 || encoded[6] != 0 || encoded[7] != 0 {
		return Frame{}, errors.New("terminal frame flags and reserved bytes must be zero")
	}
	sessionIDLength := int(encoded[5])
	payloadLength := int(binary.BigEndian.Uint32(encoded[16:20]))
	if sessionIDLength == 0 {
		return Frame{}, errors.New("terminal frame session id is empty")
	}
	if payloadLength > MaxPayloadSize {
		return Frame{}, errors.New("terminal frame payload exceeds the size limit")
	}
	expectedLength := HeaderSize + sessionIDLength + payloadLength
	if len(encoded) != expectedLength {
		return Frame{}, fmt.Errorf("terminal frame length = %d, want %d", len(encoded), expectedLength)
	}
	frame := Frame{
		Type: FrameType(encoded[3]), SessionID: string(encoded[HeaderSize : HeaderSize+sessionIDLength]),
		Sequence: binary.BigEndian.Uint64(encoded[8:16]), Payload: encoded[HeaderSize+sessionIDLength:],
	}
	if err := validateFrame(frame); err != nil {
		return Frame{}, err
	}
	frame.Payload = append([]byte(nil), frame.Payload...)
	return frame, nil
}

func validateFrame(frame Frame) error {
	sessionID := []byte(frame.SessionID)
	if len(sessionID) == 0 || len(sessionID) > MaxSessionIDSize || !utf8.ValidString(frame.SessionID) {
		return errors.New("invalid terminal frame session id")
	}
	if len(frame.Payload) > MaxPayloadSize {
		return errors.New("terminal frame payload exceeds the size limit")
	}
	switch frame.Type {
	case FrameInput:
		if frame.Sequence != 0 {
			return errors.New("terminal input sequence must be zero")
		}
	case FrameOutput:
		if frame.Sequence == 0 {
			return errors.New("terminal output sequence must be positive")
		}
	default:
		return fmt.Errorf("unsupported terminal frame type %d", frame.Type)
	}
	return nil
}
