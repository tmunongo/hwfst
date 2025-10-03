package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	influxdb2 "github.com/influxdata/influxdb-client-go/v2"

	"github.com/showwin/speedtest-go/speedtest"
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
	var speedtestClient = speedtest.New()

	serverList, _ := speedtestClient.FetchServers()
	targets, _ := serverList.FindServer([]int{})

	for _, s := range targets {
		s.PingTest(nil)
		s.DownloadTest()
		s.UploadTest()

		fmt.Printf("Ping: %d ms\n", s.Latency.Milliseconds())
		fmt.Printf("Download: %.2f Mbps\n", s.DLSpeed)
		fmt.Printf("Upload: %.2f Mbps\n", s.ULSpeed)

		result := Result{
			Timestamp: time.Now().Format(time.RFC3339),
			Ping:      s.Latency.Milliseconds(),
			Download:  float64(s.DLSpeed),
			Upload:    float64(s.ULSpeed),
			Server:    s.Name,
			ISP:       s.Sponsor,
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

		break
	}
	return nil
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