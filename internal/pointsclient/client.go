package pointsclient

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"strings"
	"time"
)

const storefrontAccrualRate = 10 // pts per USD spent

func CorePointsURL() string {
	if url := os.Getenv("CORE_POINTS_BASE_URL"); url != "" {
		return strings.TrimRight(url, "/")
	}
	return "http://localhost:3001"
}

func NotifyAccrual(customerID, orderID string, subtotalUSD float64) {
	if customerID == "" {
		return
	}
	earned := int(math.Round(subtotalUSD * storefrontAccrualRate))
	if earned <= 0 {
		return
	}
	body, _ := json.Marshal(map[string]any{
		"customerId":  customerID,
		"points":      earned,
		"referenceId": orderID,
		"source":      "core-ecommerce",
		"description": fmt.Sprintf("Purchase accrual for order %s (%.2f USD × %d pts/USD)", orderID, subtotalUSD, storefrontAccrualRate),
	})
	url := CorePointsURL() + "/v1/points/accrue"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(body)))
	if err != nil {
		log.Printf("points_accrue: build request failed: %v", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Printf("points_accrue: request failed: %v", err)
		return
	}
	defer resp.Body.Close()
	log.Printf("points_accrue: order=%s customer=%s earned=%d status=%d", orderID, customerID, earned, resp.StatusCode)
}

func NotifyRedemption(customerID, orderID string, redeemedPoints int) {
	if customerID == "" || redeemedPoints <= 0 {
		return
	}
	body, _ := json.Marshal(map[string]any{
		"customerId":  customerID,
		"points":      redeemedPoints,
		"referenceId": orderID,
		"source":      "core-ecommerce",
		"description": fmt.Sprintf("Points redeemed for order %s (%d pts)", orderID, redeemedPoints),
	})
	url := CorePointsURL() + "/v1/points/redeem"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(body)))
	if err != nil {
		log.Printf("points_redeem: build request failed: %v", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Printf("points_redeem: request failed: %v", err)
		return
	}
	defer resp.Body.Close()
	log.Printf("points_redeem: order=%s customer=%s redeemed=%d status=%d", orderID, customerID, redeemedPoints, resp.StatusCode)
}
