package release

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// readMetadata reads one release metadata document of at most limit bytes.
func readMetadata(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = fmt.Errorf("release metadata is larger than %d bytes", limit)
	}
	return data, err
}

// decodeMetadata decodes exactly one JSON value in which every object names
// each field once. The standard decoder keeps the last of several matching
// names, in any letter case, and ignores what follows the value, so a manifest
// could name one release to the bootstrap and another to Go (TS-06.R40).
func decodeMetadata(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := checkUniqueFields(dec); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after the JSON value")
	}
	return json.Unmarshal(data, v)
}

func checkUniqueFields(dec *json.Decoder) error {
	token, err := dec.Token()
	if err != nil {
		return err
	}
	delim, nested := token.(json.Delim)
	if !nested {
		return nil
	}
	seen := map[string]bool{}
	for dec.More() {
		if delim == '{' {
			key, err := dec.Token()
			if err != nil {
				return err
			}
			// Both steps are needed to fold every letter the decoder folds.
			name := strings.ToLower(strings.ToUpper(key.(string)))
			if seen[name] {
				return fmt.Errorf("field %q appears more than once", key)
			}
			seen[name] = true
		}
		if err := checkUniqueFields(dec); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}
