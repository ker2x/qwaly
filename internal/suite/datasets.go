// datasets.go embeds the three third-party dataset JSON files and decodes them
// into row structs.

package suite

import (
	"embed"
	"encoding/json"
)

//go:embed data/gsm8k-platinum-200.json data/mmlu-pro-300.json data/math500.json
var dataFS embed.FS

// Gsm8kRow is one row of gsm8k-platinum-200.json (see NOTICE.md).
type Gsm8kRow struct {
	N      int    `json:"n"`
	Q      string `json:"q"`
	A      int64  `json:"a"`
	Status string `json:"status"`
}

// Math500Row is one row of math500.json (see NOTICE.md).
type Math500Row struct {
	ID      string `json:"id"`
	Q       string `json:"q"`
	A       string `json:"a"`
	Subject string `json:"subject"`
	Level   int    `json:"level"`
}

// MmluProRow is one row of mmlu-pro-300.json (see NOTICE.md).
type MmluProRow struct {
	N   int      `json:"n"`
	Cat string   `json:"cat"`
	Q   string   `json:"q"`
	O   []string `json:"o"`
	A   string   `json:"a"`
	Src string   `json:"src"`
}

func loadGsm8k() ([]Gsm8kRow, error) {
	var rows []Gsm8kRow
	b, err := dataFS.ReadFile("data/gsm8k-platinum-200.json")
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func loadMmluPro() ([]MmluProRow, error) {
	var rows []MmluProRow
	b, err := dataFS.ReadFile("data/mmlu-pro-300.json")
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func loadMath500() ([]Math500Row, error) {
	var rows []Math500Row
	b, err := dataFS.ReadFile("data/math500.json")
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}
