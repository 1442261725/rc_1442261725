package worker

import "time"

// RetryBucket identifies a retry delay bucket.
type RetryBucket string

const (
	RetryBucket1m  RetryBucket = "1m"
	RetryBucket5m  RetryBucket = "5m"
	RetryBucket15m RetryBucket = "15m"
	RetryBucket1h  RetryBucket = "1h"
	RetryBucket6h  RetryBucket = "6h"
	RetryBucket24h RetryBucket = "24h"
)

// BucketForRetryCount returns the appropriate retry bucket for the given retry count.
func BucketForRetryCount(retryCount int) RetryBucket {
	switch retryCount {
	case 1:
		return RetryBucket1m
	case 2:
		return RetryBucket5m
	case 3:
		return RetryBucket15m
	case 4:
		return RetryBucket1h
	case 5:
		return RetryBucket6h
	default:
		return RetryBucket24h
	}
}

// RetryDelay returns the delay for a retry bucket.
func RetryDelay(bucket RetryBucket) time.Duration {
	switch bucket {
	case RetryBucket1m:
		return time.Minute
	case RetryBucket5m:
		return 5 * time.Minute
	case RetryBucket15m:
		return 15 * time.Minute
	case RetryBucket1h:
		return time.Hour
	case RetryBucket6h:
		return 6 * time.Hour
	case RetryBucket24h:
		return 24 * time.Hour
	default:
		return 0
	}
}
