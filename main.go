package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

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

func main() {
	var rootCmd = &cobra.Command{Use: "hwfst"}
	rootCmd.AddCommand(&cobra.Command{
		Use:   "check",
		Short: "Run a speed test",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSpeedTest()
		},
	})

	if err := rootCmd.Execute(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}

func runSpeedTest() error {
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
