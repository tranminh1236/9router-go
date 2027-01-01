package media

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"io"
	"strconv"
	"strings"
)

// Voyage uses output_dimension for its variable-size models. Older hosted
// models return their fixed-size vector when no explicit option is sent.
func buildVoyageEmbeddingsBody(raw []byte, model string) ([]byte, error) {
	var opts struct {
		Input           any     `json:"input"`
		InputType       *string `json:"input_type"`
		Dimensions      any     `json:"dimensions"`
		EncodingFormat  *string `json:"encoding_format"`
		OutputDimension *int    `json:"output_dimension"`
		OutputDType     *string `json:"output_dtype"`
		Truncation      *bool   `json:"truncation"`
	}
	if err := json.Unmarshal(raw, &opts); err != nil {
		return nil, errors.New("invalid Voyage embedding options")
	}
	switch input := opts.Input.(type) {
	case string:
		if input == "" {
			return nil, errors.New("Voyage input is required")
		}
	case []any:
		if len(input) == 0 || len(input) > 1000 {
			return nil, errors.New("Voyage input must contain 1 to 1000 strings")
		}
		for _, text := range input {
			if _, ok := text.(string); !ok {
				return nil, errors.New("Voyage input must contain only strings")
			}
		}
	default:
		return nil, errors.New("Voyage input must be a string or an array of strings")
	}
	body := map[string]any{"model": model, "input": opts.Input}
	if opts.InputType != nil {
		inputType := strings.ToLower(strings.TrimSpace(*opts.InputType))
		if inputType != "query" && inputType != "document" {
			return nil, errors.New("Voyage input_type must be query or document")
		}
		body["input_type"] = inputType
	}
	if opts.EncodingFormat != nil {
		switch *opts.EncodingFormat {
		case "float":
		case "base64":
			body["encoding_format"] = *opts.EncodingFormat
		default:
			return nil, errors.New("Voyage encoding_format must be float or base64")
		}
	}
	// Honor documented provider-native options that Go previously forwarded.
	if opts.OutputDType != nil {
		body["output_dtype"] = *opts.OutputDType
	}
	if opts.Truncation != nil {
		body["truncation"] = *opts.Truncation
	}
	if opts.OutputDimension != nil && (opts.Dimensions == nil || opts.Dimensions == "") {
		body["output_dimension"] = *opts.OutputDimension
	}
	if opts.Dimensions != nil && opts.Dimensions != "" {
		size, _ := opts.Dimensions.(float64)
		if value, ok := opts.Dimensions.(string); ok {
			size, _ = strconv.ParseFloat(strings.TrimSpace(value), 64)
		}
		switch model {
		case "voyage-3-large", "voyage-4-large", "voyage-4", "voyage-4-lite", "voyage-3.5", "voyage-3.5-lite", "voyage-code-3":
			if size != 256 && size != 512 && size != 1024 && size != 2048 {
				return nil, errors.New("unsupported dimensions for this Voyage model")
			}
			body["output_dimension"] = size
		case "voyage-finance-2", "voyage-law-2", "voyage-multilingual-2":
			if size != 1024 {
				return nil, errors.New("unsupported dimensions for this Voyage model")
			}
		default:
			return nil, errors.New("unsupported dimensions for this Voyage model")
		}
	}
	return json.Marshal(body, json.Deterministic(true))
}

func readVoyageEmbeddingsResponse(r io.Reader) ([]byte, error) {
	// Allow a full 1000-input batch at 2048 dimensions while bounding the
	// response we buffer to add the OpenAI-compatible counter.
	const maxBody = 64 << 20
	raw, err := io.ReadAll(io.LimitReader(r, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxBody {
		return nil, errors.New("Voyage embedding response exceeds size limit")
	}
	var response map[string]jsontext.Value
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, err
	}
	var usage struct {
		Total      *int64 `json:"total_tokens"`
		Input      *int64 `json:"input_tokens"`
		Prompt     *int64 `json:"prompt_tokens"`
		Completion int64  `json:"completion_tokens"`
		Output     int64  `json:"output_tokens"`
		Estimated  bool   `json:"estimated"`
	}
	if err := json.Unmarshal(response["usage"], &usage); err != nil || usage.Total == nil ||
		*usage.Total < 0 || *usage.Total > (1<<53)-1 || usage.Input != nil || usage.Prompt != nil ||
		usage.Completion != 0 || usage.Output != 0 || usage.Estimated {
		return raw, nil
	}
	var counts map[string]jsontext.Value
	if err := json.Unmarshal(response["usage"], &counts); err != nil {
		return raw, nil
	}
	counts["prompt_tokens"] = counts["total_tokens"]
	response["usage"], err = json.Marshal(counts)
	if err != nil {
		return nil, err
	}
	return json.Marshal(response)
}
