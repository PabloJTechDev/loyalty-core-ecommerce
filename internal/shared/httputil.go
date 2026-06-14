package shared

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
)

const MaxBodyBytes = 1024 * 1024

var ErrPayloadTooLarge = errors.New("payload_too_large")

func WriteJSON(response http.ResponseWriter, status int, payload any) {
	response.Header().Set("Content-Type", "application/json")
	response.WriteHeader(status)
	_ = json.NewEncoder(response).Encode(payload)
}

func DecodePayload[T any](bytes []byte) (T, error) {
	var payload T
	err := json.Unmarshal(bytes, &payload)
	return payload, err
}

func DecodeJSONBody(r *http.Request, target any) error {
	limitedBody := io.LimitReader(r.Body, MaxBodyBytes+1)
	body, err := io.ReadAll(limitedBody)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if len(body) > MaxBodyBytes {
		return ErrPayloadTooLarge
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return io.EOF
	}
	if err := json.Unmarshal(body, target); err != nil {
		return err
	}
	return nil
}

func RoundUSD(value float64) float64 { return math.Round(value*100) / 100 }

func MinInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func MaxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
