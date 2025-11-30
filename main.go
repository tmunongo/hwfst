package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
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

type model struct {
	step      int
	spinner   int
	pingMs    int64
	download  float64
	upload    float64
	err       error
	useInflux bool
	config    Config
}

type tickMsg time.Time
type testCompleteMsg struct {
	step  int
	value float64
	err   error
}

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func (m model) Init() tea.Cmd {
	return tea.Batch(
		tickCmd(),
		runPingTest,
	)
}

func tickCmd() tea.Cmd {
	return tea.Tick(time.Millisecond*80, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func runPingTest() tea.Msg {
	pingMs, err := measurePing()
	return testCompleteMsg{step: 0, value: float64(pingMs), err: err}
}

func runDownloadTest() tea.Msg {
	downloadMbps, err := measureDownload()
	return testCompleteMsg{step: 1, value: downloadMbps, err: err}
}

func runUploadTest() tea.Msg {
	uploadMbps, err := measureUpload()
	return testCompleteMsg{step: 2, value: uploadMbps, err: err}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}

	case tickMsg:
		m.spinner = (m.spinner + 1) % len(spinnerFrames)
		return m, tickCmd()

	case testCompleteMsg:
		if msg.err != nil {
			m.err = msg.err
			return m, tea.Quit
		}

		switch msg.step {
		case 0:
			m.pingMs = int64(msg.value)
			m.step = 1
			return m, runDownloadTest
		case 1:
			m.download = msg.value
			m.step = 2
			return m, runUploadTest
		case 2:
			m.upload = msg.value
			m.step = 3
			return m, m.saveResults()
		}
	}

	return m, nil
}

func (m model) saveResults() tea.Cmd {
	return func() tea.Msg {
		result := Result{
			Timestamp: time.Now().Format(time.RFC3339),
			Ping:      m.pingMs,
			Download:  m.download,
			Upload:    m.upload,
			Server:    "Cloudflare",
			ISP:       "N/A",
		}

		if err := saveResult(result); err != nil {
			return testCompleteMsg{step: 3, err: err}
		}

		if m.useInflux {
			if err := saveToInflux(result, m.config); err != nil {
				fmt.Printf("\nWarning: Failed to save to InfluxDB: %v\n", err)
			}
		}

		return testCompleteMsg{step: 3, value: 0, err: nil}
	}
}

func (m model) View() string {
	if m.err != nil {
		return fmt.Sprintf("\n❌ Error: %v\n\n", m.err)
	}

	var s string
	s += "\n  Speed Test\n\n"

	checkStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	spinStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	pendingStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("8"))

	if m.step > 0 {
		s += fmt.Sprintf("  %s Latency: %d ms\n", checkStyle.Render("✓"), m.pingMs)
	} else {
		s += fmt.Sprintf("  %s Testing latency...\n", spinStyle.Render(spinnerFrames[m.spinner]))
	}

	if m.step > 1 {
		s += fmt.Sprintf("  %s Download: %.2f Mbps\n", checkStyle.Render("✓"), m.download)
	} else if m.step == 1 {
		s += fmt.Sprintf("  %s Testing download...\n", spinStyle.Render(spinnerFrames[m.spinner]))
	} else {
		s += fmt.Sprintf("  %s Download: pending\n", pendingStyle.Render("○"))
	}

	if m.step > 2 {
		s += fmt.Sprintf("  %s Upload: %.2f Mbps\n", checkStyle.Render("✓"), m.upload)
	} else if m.step == 2 {
		s += fmt.Sprintf("  %s Testing upload...\n", spinStyle.Render(spinnerFrames[m.spinner]))
	} else {
		s += fmt.Sprintf("  %s Upload: pending\n", pendingStyle.Render("○"))
	}

	if m.step == 3 {
		s += "\n  " + checkStyle.Render("All tests complete!") + "\n"
		return s
	}

	return s
}

func main() {
	var useInflux bool
	var config Config

	var rootCmd = &cobra.Command{Use: "hwfst"}

	checkCmd := &cobra.Command{
		Use:   "check",
		Short: "Run a speed test",
		RunE: func(cmd *cobra.Command, args []string) error {
			m := model{
				step:      0,
				useInflux: useInflux,
				config:    config,
			}
			p := tea.NewProgram(m)
			finalModel, err := p.Run()
			if err != nil {
				return err
			}
			if finalModel.(model).err != nil {
				return finalModel.(model).err
			}
			return nil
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
	const downloadSize = 1 * 1024 * 1024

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
	const uploadSize = 5 * 1024 * 1024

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