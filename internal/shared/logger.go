package shared

import (
	"encoding/json"
	"fmt"
	"time"
)

type LogFields map[string]any

func LogEvent(event string, fields LogFields) {
	payload := map[string]any{
		"ts":      time.Now().UTC().Format(time.RFC3339),
		"service": "loyalty-core-ecommerce",
		"event":   event,
	}
	for key, value := range fields {
		if value != nil {
			payload[key] = value
		}
	}
	bytes, err := json.Marshal(payload)
	if err != nil {
		fmt.Printf("{\"ts\":\"%s\",\"service\":\"loyalty-core-ecommerce\",\"event\":\"logger.error\",\"message\":\"json_marshal_failed\"}\n",
			time.Now().UTC().Format(time.RFC3339))
		return
	}
	fmt.Println(string(bytes))
}
