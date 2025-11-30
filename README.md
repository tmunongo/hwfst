# Building a speedtest CLI in Go

# TLDR

I've been fighting local ISPs for months, now, because their internet speeds in reality are often a fraction of what they promise. So, I decided to build a full NOC with:

- Go ([Bubbletea](https://github.com/charmbracelet/bubbletea))
- InfluxDB
- Grafana
- Cloudflare

### Sample

```bash
 ./hwfst check

  Speed Test

  ✓ Latency: 1001 ms
  ✓ Download: 0.42 Mbps
  ✓ Upload: 0.82 Mbps

  All tests complete!
```

## How to use

```bash
git clone https://github.com/tmunongo/hwfst.git

cd hwfst

make

./hwfst check
```

# Intro

Picking an ISP in Zimbabwe is an extreme sport. I recently switched from an ISP that promised "up to 5Mbps" on my plan to one that promises "up to 20Mbps". In reality, with the latter, I rarely see anything over 2Mbps. All my complaints have received the same pushback: *"we are experiencing some network degradation at the moment, but things should improve within the next few hours"*.

But guess what? They never do.

That's when I realised I needed a simple way to measure and record my internet speeds around the clock, on demand, without opening a browser.

In this post, I'll show how I wrote a working speed test CLI in about 30 mins in Go, and integrated it with Grafana to create a production-grade dashboard that I can present as undeniable evidence that this network is trash *around the clock*.

# Measuring internet speed is not so straightforward

Before diving into code, let's answer the annoying ISP question: when they say *"5 Mbps"*, what are they actually measuring?

Well, first of all, **Mbps ≠ MB/s**. It's a small distinction that makes a big difference. Less technical people may not know that the lowercase *b* is bits. With 8 bits in a byte, it means you have to divide that figure by 8 to get bytes. So, *5 Mbps* is actually *~0.625MB/s*.

But, if that ended being my internet speed in practice, I could live with that. Unfortunately, **TCP[^1] overhead eats into the numbers**. Every transmitted packet has headers which, depending on the protocol, can cost you ~3-7% of your bandwidth.

Then, finally, there's **ping** - the time for a packet to travel from your device to the server and back - which determines how fast the connection *feels*. A high ping can make a 100 Mbps connection *feel* slower than a 10 Mbps one.

## The MTU rabbit hole

Something I learned along the way is that *effective speed* depends on the *Maximum Transmission Unit (MTU)*. This is the largest[^2] data packet that can be transmitted on a network.

This matters because of something called *TCP slow start*. When you first open a connection, TCP rapidly ramps up the number of packets sent in order to find the threshold point at which the network becomes congested. With every transmission, more packets are sent, until the connection is saturated. 

That's why speed tests have to run for 10+ seconds - the first second is always slow.

## Buffer bloat: the speed test lie

During a speed test, the test pushes packets *as fast as possible*. However, most modern routers have *huge* buffers (sometimes 100+ packets) which hold packets waiting to be sent. This is intended to maximise **throughput** (raw download speed). However, during a speed test, this gives the false impression of a high, stable speed because the data is going *somewhere* (into the buffer).

In real life usage, however, these buffers cause *high latency under load* and *jitter*. When the buffer is full (e.g. during a large download or stream), any new, latency-sensitive traffic like a *Zoom call* or *game* has to wait in a huge queue behind all that streaming data. This wait increases your *Round-Trip Time (RTT)* dramatically, something that you can verify by starting a huge download and running the `ping` command.

```shell
ping 8.8.8.8
PING 8.8.8.8 (8.8.8.8) 56(84) bytes of data.
64 bytes from 8.8.8.8: icmp_seq=1 ttl=111 time=47.0 ms
64 bytes from 8.8.8.8: icmp_seq=2 ttl=111 time=41.0 ms
64 bytes from 8.8.8.8: icmp_seq=3 ttl=111 time=43.1 ms
64 bytes from 8.8.8.8: icmp_seq=4 ttl=111 time=40.5 ms
64 bytes from 8.8.8.8: icmp_seq=5 ttl=111 time=42.6 ms
64 bytes from 8.8.8.8: icmp_seq=6 ttl=111 time=78.1 ms
64 bytes from 8.8.8.8: icmp_seq=7 ttl=111 time=91.5 ms
64 bytes from 8.8.8.8: icmp_seq=8 ttl=111 time=120 ms
64 bytes from 8.8.8.8: icmp_seq=9 ttl=111 time=130 ms
```

This image shows how truly bad it can get at times:

![image](image.png)

My ping jumped from 47ms to 130ms (it would probably get worse if I let it keep going), clearly the result of a full, unmanaged buffer or, **Buffer Bloat**.

# Building the measurement tool

I'll be using [Cobra](https://github.com/spf13/cobra) to build a `hwfst check` command to test my network speed.

My initial plan was to keep things simple and use a library like `speedtest-go` that handles server discovery and the speed test protocol. However, I discovered that cloudflare has simple HTTP endpoints: `/__down` and `/__up` which, in my opinion, is in line with Go's philosophy of keeping things minimal and simple. 

> Fun fact: ISPs often host their own `speedtest.net` servers, sometimes on the same network segment. That's why some results may look suspiciously perfect - you're essentially testing the speed to a server in the same building.

The tradeoff, of course, is that I'll lose some metadata (ISP info, precise server locations), but the plan was always to build something lightweight, so simplicity won out.

```go
// download
const downloadSize = 100 * 1024 * 1024 // 100 MB

// ...

resp, err := http.Get(fmt.Sprintf("https://speed.cloudflare.com/__down?bytes=%d", downloadSize))

// ...

bytesRead, err := io.Copy(io.Discard, resp.Body)
    duration := time.Since(start).Seconds()
    mbps := (float64(bytesRead) * 8) / (duration * 1024 * 1024)
```

Upload testing presents an interesting challenge because you want to send megabytes of data but don't really care about the content. Allocating 25MB of memory just to send zeros is wasteful. Instead, I used a simple `InfiniteReader` that returns whatever buffer size is requested, filled with zeros.

```go
type infiniteReader struct{}

func (r *infiniteReader) Read(p []byte) (n int, err error) {
    return len(p), nil
}
```

This is wrapped in an `io.LimitedReader` to cap the total bytes sent, giving an efficient upload test that uses minimal memory regardless of upload size.

```go
const uploadSize = 25 * 1024 * 1024

// ...

resp, err := http.Post("https://speed.cloudflare.com/__up", "application/octet-stream", 
        &io.LimitedReader{R: &infiniteReader{}, N: int64(uploadSize)})
        
// ...
```

# Recording results

I could just print these results and call it a day, but I wanted a *record*. So, I decided to log the results to a file.

In line with keeping things simple, I went with Go's standard **encoding/json** even though it ["has its flaws"](https://go.dev/blog/jsonv2-exp#behavior-flaws) and alternatives like **json-iterator** and **easy-json** exist. There's also **json/v2** which is still experimental.

However, using a JSON array requires reading and rewriting the entire file each time, which is not great since I plan to be running speed tests periodically. Instead, I went with JSON Lines (JSONL) which solves this elegantly by making each result a complete JSON object on its own line.

```go
func saveResult(result Result) error {
    f, err := os.OpenFile("results.jsonl", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
    if err != nil {
        return err
    }
    defer f.Close()
    // Each result is a complete JSON object on one line
    return json.NewEncoder(f).Encode(result)
}
```

It means I can simply append to the file and tools like `tail`, `grep`, and `jq` will work naturally with the format. That means I can do something like this:

```bash
tail -f results.jsonl | jq '.download_mbps'
```

and watch my speeds in real-time.

It's also *streamable*, allowing me to *potentially* process gigabytes line-by-line without loading them all into memory.

# From simple CLI to "ISP Monitoring NOC" with Grafana

The JSONL file is nice, but there's nothing more concrete than a *Grafana dashboard* that looks like you're running an enterprise network operations centre.

But, Grafana doesn't actually store any data itself. It's basically a frontend that allows you to plug in a [time series DB](https://en.wikipedia.org/wiki/Time_series_database) (e.g. InfluxDB, Prometheus), and Grafana visualises it. This allows it to be both ridiculously powerful and lightweight.

I'll set up InfluxDB as a nice-to-have, which means my results will always be saved to the local JSONL file first, then the program will attempt to push to InfluxDB. This way, I can keep monitoring even if something goes wrong with my set up.

```go
if useInflux {
    if err := saveToInflux(result, config); err != nil {
        fmt.Printf("Warning: Failed to save to InfluxDB: %v\n", err)
    } else {
        fmt.Println("✓ Saved to InfluxDB")
    }
}

func saveToInflux(result Result, config Config) error {
    // ... setup client and point ...
    ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
    defer cancel()
    
    return writeAPI.WritePoint(ctx, p)
}
```

After setting up both InfluxDB and Grafana via *docker compose*, I can add InfluxDB as a data source in Grafana using *Flux query language*.

[^1]: TCP is the Transmission Control Protocol, is a reliable networking protocol that allows two computers to communicate \
[^2]: Most home connections use 1500 bytes (Ethernet standard), but if you're on DSL, it might be 1492 (PPPoE overhead). 