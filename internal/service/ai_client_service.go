package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"time"

	"github.com/ahmed/medical-ai-backend/internal/domain"
	"github.com/ahmed/medical-ai-backend/pkg/utils"
)

type aiClientService struct {
	baseURL    string
	httpClient *http.Client
}

// NewAIClientService creates an HTTP client for communicating with the Python AI worker.
func NewAIClientService(baseURL string, timeout time.Duration) domain.AIClientService {
	return &aiClientService{
		baseURL: strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

func (c *aiClientService) Predict(ctx context.Context, frontImage *utils.ValidatedImage, sideImage *utils.ValidatedImage) (*domain.AIPredictResponse, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	if err := writeMultipartImage(writer, "front_image", frontImage); err != nil {
		return nil, fmt.Errorf("failed encoding front_image: %w", err)
	}
	if sideImage != nil {
		if err := writeMultipartImage(writer, "side_image", sideImage); err != nil {
			return nil, fmt.Errorf("failed encoding side_image: %w", err)
		}
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("failed closing multipart payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/internal/predict", &body)
	if err != nil {
		return nil, fmt.Errorf("failed creating AI worker request: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrAIWorkerUnavailable, err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 5*1024*1024))
	if err != nil {
		return nil, fmt.Errorf("%w: failed reading AI worker response: %v", domain.ErrAIWorkerUnavailable, err)
	}

	if resp.StatusCode >= 500 {
		return nil, fmt.Errorf("%w: worker returned HTTP %d: %s", domain.ErrAIWorkerUnavailable, resp.StatusCode, string(respBytes))
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("AI worker rejected image with HTTP %d: %s", resp.StatusCode, string(respBytes))
	}

	var result domain.AIPredictResponse
	if err := json.Unmarshal(respBytes, &result); err != nil {
		return nil, fmt.Errorf("failed decoding AI worker JSON: %w", err)
	}
	return &result, nil
}

func (c *aiClientService) Health(ctx context.Context) error {
	healthCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(healthCtx, http.MethodGet, c.baseURL+"/internal/health", nil)
	if err != nil {
		return err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ai worker health returned status %d", resp.StatusCode)
	}
	return nil
}

func writeMultipartImage(writer *multipart.Writer, fieldName string, img *utils.ValidatedImage) error {
	header := make(textproto.MIMEHeader)
	filename := img.Filename
	if strings.TrimSpace(filename) == "" {
		filename = fieldName + img.Extension
	}
	escapedFilename := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(filename)
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, fieldName, escapedFilename))
	header.Set("Content-Type", img.ContentType)

	part, err := writer.CreatePart(header)
	if err != nil {
		return err
	}
	_, err = part.Write(img.Data)
	return err
}

