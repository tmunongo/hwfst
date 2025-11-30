package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"
    "io"
    "net/http"

	influxdb2 "github.com/influxdata/influxdb-client-go/v2"

	"github.com/spf13/cobra"
)

type Result struct {
	Timestamp string  `json:"timestamp"`
	Ping      int64   `json:"ping_ms"`
	Download  float64 `json:"download_mbps"`
	Upload    float64 `json:"upload_mbps"`
	Server    string  `json:"server"`
	ISP       string  `json:"isp"`
}

type Config struct {
	InfluxURL    string
	InfluxToken  string
	InfluxOrg    string
	InfluxBucket string
}

func main() {
	var useInflux bool
	var config Config

	var rootCmd = &cobra.Command{Use: "hwfst"}
	
	checkCmd := &cobra.Command{
		Use:   "check",
		Short: "Run a speed test",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSpeedTest(useInflux, config)
		},
	}

	checkCmd.Flags().BoolVar(&useInflux, "influx", false, "Send results to InfluxDB")
	checkCmd.Flags().StringVar(&config.InfluxURL, "influx-url", "http://localhost:8086", "InfluxDB URL")
	checkCmd.Flags().StringVar(&config.InfluxToken, "influx-token", "", "InfluxDB token")
	checkCmd.Flags().StringVar(&config.InfluxOrg, "influx-org", "", "InfluxDB organization")
	checkCmd.Flags().StringVar(&config.InfluxBucket, "influx-bucket", "speed_test", "InfluxDB bucket")

	rootCmd.AddCommand(checkCmd)

	if err := rootCmd.Execute(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}

func runSpeedTest(useInflux bool, config Config) error {
    // Ping test
    pingMs, err := measurePing()
    if err != nil {
        return fmt.Errorf("ping test failed: %w", err)
    }
    
    // Download test
    downloadMbps, err := measureDownload()
    if err != nil {
        return fmt.Errorf("download test failed: %w", err)
    }
    
    // Upload test
    uploadMbps, err := measureUpload()
    if err != nil {
        return fmt.Errorf("upload test failed: %w", err)
    }
    
    fmt.Printf("Ping: %d ms\n", pingMs)
    fmt.Printf("Download: %.2f Mbps\n", downloadMbps)
    fmt.Printf("Upload: %.2f Mbps\n", uploadMbps)
    
    result := Result{
        Timestamp: time.Now().Format(time.RFC3339),
        Ping:      pingMs,
        Download:  downloadMbps,
        Upload:    uploadMbps,
        Server:    "Cloudflare",
        ISP:       "N/A",
    }
    
    if err := saveResult(result); err != nil {
        return err
    }
    
    if useInflux {
        if err := saveToInflux(result, config); err != nil {
            fmt.Printf("Warning: Failed to save to InfluxDB: %v\n", err)
        } else {
            fmt.Println("✓ Saved to InfluxDB")
        }
    }
    
    return nil
}

func measurePing() (int64, error) {
    start := time.Now()
    resp, err := http.Get("https://speed.cloudflare.com/__down?bytes=1")
    if err != nil {
        return 0, err
    }
    defer resp.Body.Close()
    io.Copy(io.Discard, resp.Body)
    
    return time.Since(start).Milliseconds(), nil
}

func measureDownload() (float64, error) {
    const downloadSize = 100 * 1024 * 1024 // 10 MB
    
    start := time.Now()
    resp, err := http.Get(fmt.Sprintf("https://speed.cloudflare.com/__down?bytes=%d", downloadSize))
    if err != nil {
        return 0, err
    }
    defer resp.Body.Close()
    
    bytesRead, err := io.Copy(io.Discard, resp.Body)
    if err != nil {
        return 0, err
    }
    
    duration := time.Since(start).Seconds()
    mbps := (float64(bytesRead) * 8) / (duration * 1024 * 1024)
    
    return mbps, nil
}

func measureUpload() (float64, error) {
    const uploadSize = 5 * 1024 * 1024 // 5 MB
        
    start := time.Now()
    resp, err := http.Post("https://speed.cloudflare.com/__up", "application/octet-stream", 
        &io.LimitedReader{R: &infiniteReader{}, N: int64(uploadSize)})
    if err != nil {
        return 0, err
    }
    defer resp.Body.Close()
    io.Copy(io.Discard, resp.Body)
    
    duration := time.Since(start).Seconds()
    mbps := (float64(uploadSize) * 8) / (duration * 1024 * 1024)
    
    return mbps, nil
}

type infiniteReader struct{}

func (r *infiniteReader) Read(p []byte) (n int, err error) {
    return len(p), nil
}

func saveResult(result Result) error {
	f, err := os.OpenFile("results.jsonl", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()

	// use jsonl (JSON Lines) instead of a JSON array
	return json.NewEncoder(f).Encode(result)
}

func saveToInflux(result Result, config Config) error {
	client := influxdb2.NewClient(config.InfluxURL, config.InfluxToken)
	defer client.Close()

	writeAPI := client.WriteAPIBlocking(config.InfluxOrg, config.InfluxBucket)

	timestamp, err := time.Parse(time.RFC3339, result.Timestamp)
	if err != nil {
		return err
	}

	p := influxdb2.NewPoint("speed_test",
		map[string]string{
			"server": result.Server,
			"isp":    result.ISP,
		},
		map[string]interface{}{
			"ping_ms":       result.Ping,
			"download_mbps": result.Download,
			"upload_mbps":   result.Upload,
		},
		timestamp)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	
	return writeAPI.WritePoint(ctx, p)
}