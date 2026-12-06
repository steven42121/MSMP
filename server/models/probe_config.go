package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
)

// ProbeConfig stores public plugin settings as JSON text in SQLite and PostgreSQL.
type ProbeConfig map[string]string

func (config ProbeConfig) Value() (driver.Value, error) {
	if len(config) == 0 {
		return nil, nil
	}
	encoded, err := json.Marshal(config)
	return string(encoded), err
}

func (config *ProbeConfig) Scan(value interface{}) error {
	*config = nil
	switch v := value.(type) {
	case nil:
		return nil
	case string:
		return json.Unmarshal([]byte(v), config)
	case []byte:
		return json.Unmarshal(v, config)
	default:
		return fmt.Errorf("invalid probe config storage type %T", value)
	}
}
