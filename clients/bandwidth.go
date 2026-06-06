package clients

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptrace"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bruceharrison1984/cloudflare-speed-test/types"
)

type IBandwidthClient interface {
	RunTest(ctx context.Context, url string, testId int64, payloadLength int64, testType types.BandwidthTestType) (*types.RawBandwidthClientResult, error)
}

/* This is the client that is used during the bandwidth test */
type bandwidthTestClient struct {
	Http *http.Client
}

/* Create a new bandwidth client */
func NewBandwidthClient(http *http.Client) IBandwidthClient {
	return &bandwidthTestClient{http}
}

/* Begin running the bandwidth test */
func (client *bandwidthTestClient) RunTest(ctx context.Context, url string, testId int64, payloadLength int64, testType types.BandwidthTestType) (*types.RawBandwidthClientResult, error) {
	var handshakeComplete time.Time
	var ttfb, ttlb time.Duration

	trace := &httptrace.ClientTrace{
		GotConn: func(gci httptrace.GotConnInfo) {
			// retreiving a connection can be slow, so we don't start timing until it has completed
			handshakeComplete = time.Now()
		},
		GotFirstResponseByte: func() {
			ttfb = time.Since(handshakeComplete)
		},
		PutIdleConn: func(err error) {
			ttlb = time.Since(handshakeComplete)
		},
	}

	requestBody := client.createRequestBody(testType, payloadLength)

	requestType := http.MethodGet
	if testType == types.Upload {
		requestType = http.MethodPost
	}

	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), requestType, url, requestBody)
	if err != nil {
		return nil, err
	}

	resp, err := client.Http.Transport.RoundTrip(req)
	if err != nil {
		return nil, err
	}

	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	payloadSize := int64(len(body))
	if testType == types.Upload {
		payloadSize = payloadLength
	}

	timing, err := client.getServerTiming(&resp.Header)
	if err != nil {
		return nil, fmt.Errorf("getServerTiming failed with: %w", err)
	}

	rawResults := &types.RawBandwidthClientResult{ /// switch output based on test type
		ServerTiming:     timing,
		ResultType:       testType,
		TTFB:             ttfb,
		TTLB:             ttlb,
		PayloadSizeBytes: payloadSize, // depends on test type
	}

	return rawResults, nil
}

/* Create a zero'd out payload for use in bandwidth test */
func (runner *bandwidthTestClient) createRequestBody(testType types.BandwidthTestType, payloadLength int64) io.Reader {
	if testType == types.Download {
		return nil
	}
	rawBody := bytes.Repeat([]byte{0x30}, int(payloadLength))
	return strings.NewReader(string(rawBody))
}

// Extract server time from response headers
func (runner *bandwidthTestClient) getServerTiming(headers *http.Header) (time.Duration, error) {
	var rawTiming = headers.Get("server-timing")

	regex, _ := regexp.Compile("rtt=([0-9.]+)")
	var matches = regex.FindAllStringSubmatch(rawTiming, 2)

	if len(matches) < 1 || len(matches[0]) < 2 {
		return 0, fmt.Errorf("couldn't parse rtt '%s'", rawTiming)
	}
	rtt := matches[0][1]

	i, err := strconv.ParseFloat(rtt, 32)
	if err != nil {
		return 0, fmt.Errorf("failed to parse rtt '%s': %w", rtt, err)
	}
	return time.Duration(math.Round(i)) * time.Microsecond, nil
}
