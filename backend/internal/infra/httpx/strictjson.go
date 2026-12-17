package httpx

import (
	"bytes"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"
)

var (
	ErrJSONContentType = errors.New("invalid JSON content type")
	ErrJSONBody        = errors.New("invalid JSON body")
)

// DecodeStrictJSON accepts one JSON object up to 8 KiB. Optional fields must
// be omitted when absent. allowEmpty also accepts a zero-length body.
func DecodeStrictJSON(w http.ResponseWriter, r *http.Request, dst any, allowEmpty bool) error {
	return decodeStrictJSON(w, r, dst, allowEmpty, false)
}

// DecodeStrictNullableJSON leaves field-level null validation to the caller.
func DecodeStrictNullableJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	return decodeStrictJSON(w, r, dst, false, true)
}

func decodeStrictJSON(w http.ResponseWriter, r *http.Request, dst any, allowEmpty, allowNull bool) error {
	isJSON := hasJSONContentType(r)
	if !allowEmpty && !isJSON {
		return ErrJSONContentType
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<10))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return err
		}
		return ErrJSONBody
	}
	if allowEmpty && len(data) == 0 {
		return nil
	}
	if !isJSON {
		return ErrJSONContentType
	}
	decoder := jsontext.NewDecoder(bytes.NewReader(data))
	if decoder.PeekKind() != '{' || jsonv2.Unmarshal(data, dst, jsonv2.RejectUnknownMembers(true)) != nil {
		return ErrJSONBody
	}
	for decoder.PeekKind() != 0 {
		token, err := decoder.ReadToken()
		if err != nil || (!allowNull && token.Kind() == 'n') {
			return ErrJSONBody
		}
	}
	return nil
}

func hasJSONContentType(r *http.Request) bool {
	values := r.Header.Values("Content-Type")
	if len(values) != 1 {
		return false
	}
	contentType, _, err := mime.ParseMediaType(values[0])
	return err == nil && contentType == "application/json"
}
