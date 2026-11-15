package main

import (
	"net/http"
	"time"
)

const faviconFetchTimeout = 10 * time.Second

func faviconStatusRetryable(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooEarly ||
		status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
}
