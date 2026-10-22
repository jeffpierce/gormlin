package computeruse

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

func encodeBoundedRequest(req Request) ([]byte, error) {
	if !requestFits(req) {
		return nil, errors.New("computer helper request exceeds its size limit")
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&limitedBuffer{buffer: &buffer, remaining: maxWorkerRequestBytes})
	if err := encoder.Encode(req); err != nil {
		return nil, errors.New("computer helper request exceeds its size limit")
	}
	return buffer.Bytes(), nil
}

func requestFits(req Request) bool {
	estimate := int64(1024)
	for _, value := range []string{req.Action, req.WindowID, req.ElementID, req.ObservationID, req.Text, req.Key, req.Button, req.Executable, req.ReleaseAction} {
		estimate += int64(len(value)) * 6
		if estimate > maxWorkerRequestBytes {
			return false
		}
	}
	return true
}

type limitedBuffer struct {
	buffer    *bytes.Buffer
	remaining int
}

func (w *limitedBuffer) Write(data []byte) (int, error) {
	if len(data) > w.remaining {
		return 0, errors.New("bounded buffer limit exceeded")
	}
	w.remaining -= len(data)
	return w.buffer.Write(data)
}

func decodeWorkerResponse(data []byte) (Response, error) {
	var response Response
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&response); err != nil {
		return Response{}, fmt.Errorf("decode computer helper response: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return Response{}, errors.New("computer helper returned more than one JSON response")
	}
	return response, nil
}
