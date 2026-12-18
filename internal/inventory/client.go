package inventory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"time"
)

func loadJSON(path string, dst any) error {
	b, err := read(path, 4<<20)
	if err != nil {
		return err
	}
	return decode(bytes.NewReader(b), dst)
}

// Start sendet ausschließlich die zwei vereinbarten Felder. Antworten werden
// weder ausgewertet noch als Befehle oder Update-Quellen verwendet.
func Start(ctx context.Context, path string, report Report) error {
	var conf struct {
		URL  string `json:"url"`
		Cert string `json:"cert"`
		Key  string `json:"key"`
		CA   string `json:"ca"`
	}
	if err := loadJSON(path, &conf); err != nil {
		return err
	}
	u, err := url.Parse(conf.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return errors.New("HTTPS-Basisadresse ohne Zugangsdaten erwartet")
	}
	u.Path = ReportPath
	cfg, err := credentials(conf.Cert, conf.Key, conf.CA)
	if err != nil {
		return err
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}, Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	body, err := json.Marshal(report)
	if err != nil {
		return err
	}
	go func() {
		defer client.CloseIdleConnections()
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			if err := send(ctx, client, u.String(), body); err != nil && ctx.Err() == nil {
				log.Printf("Inventarmeldung fehlgeschlagen: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return nil
}

func send(ctx context.Context, client *http.Client, endpoint string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return errors.New(resp.Status)
	}
	return nil
}
