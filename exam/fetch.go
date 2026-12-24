package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/csv"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Everything is downloaded once, one request at a time, and kept. What is published is only "time,key": no content of the sources.
const (
	rawDir    = "exam/raw"  // as downloaded, not in the repository
	dataDir   = "exam/data" // time,key
	drawSeed  = 20261224    // stations are drawn with this seed, never chosen by looking at them
	drawCount = 12
)

type arrival struct {
	at  int64 // unix seconds
	key string
}

type source struct {
	name, from, clock string
	get               func() ([]arrival, error)
}

var sources = []source{
	{"xkcd", "https://xkcd.com/archive/ (comics 45 and later)", "day", xkcd},
	{"rust", "https://static.rust-lang.org/manifests.txt (from April 2016)", "day", rust},
	{"linux", "tags of https://github.com/torvalds/linux", "second, when the tag was signed", linux},
	{"pm25", "https://aqs.epa.gov/aqsweb/airdata/ daily_88101 of 2023 and 2024", "day", pm25},
	{"ecb", "https://www.ecb.europa.eu/stats/eurofxref/eurofxref-hist.zip", "day", ecb},
	{"buoys", "https://www.ndbc.noaa.gov/data/historical/stdmet/ of 2024", "minute, when it was observed", buoys},
	{"weather", "https://registry.opendata.aws/noaa-isd/ (ISD-Lite) of 2024", "hour, when it was observed", weather},
}

func fetch() error {
	for _, d := range []string{rawDir, dataDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	for _, s := range sources {
		out := filepath.Join(dataDir, s.name+".csv.gz")
		if _, err := os.Stat(out); err == nil {
			fmt.Println(s.name + ": already there")
			continue
		}
		list, err := s.get()
		if err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
		if err := save(out, list); err != nil {
			return err
		}
		fmt.Printf("%s: %d arrivals\n", s.name, len(list))
	}
	return checksums()
}

func save(path string, list []arrival) error {
	slices.SortFunc(list, func(a, b arrival) int {
		if a.at != b.at {
			return int(max(-1, min(1, a.at-b.at)))
		}
		return strings.Compare(a.key, b.key)
	})
	list = slices.Compact(list)
	var b bytes.Buffer
	z, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	for _, a := range list {
		fmt.Fprintf(z, "%s,%s\n", time.Unix(a.at, 0).UTC().Format(time.RFC3339), a.key)
	}
	if err := z.Close(); err != nil {
		return err
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}

func load(name string) ([]arrival, error) {
	f, err := os.Open(filepath.Join(dataDir, name+".csv.gz"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	var list []arrival
	lines := bufio.NewScanner(z)
	for lines.Scan() {
		at, key, _ := strings.Cut(lines.Text(), ",")
		t, err := time.Parse(time.RFC3339, at)
		if err != nil {
			return nil, err
		}
		list = append(list, arrival{t.Unix(), key})
	}
	return list, lines.Err()
}

func checksums() error {
	var b strings.Builder
	for _, dir := range []string{rawDir, dataDir} {
		files, err := filepath.Glob(dir + "/*.*")
		if err != nil {
			return err
		}
		for _, f := range files {
			if info, err := os.Stat(f); err == nil && info.IsDir() { // the tags of Linux
				continue
			}
			data, err := os.ReadFile(f)
			if err != nil {
				return err
			}
			if dir == rawDir || strings.HasSuffix(f, ".gz") {
				fmt.Fprintf(&b, "%x  %s\n", sha256.Sum256(data), f)
			}
		}
	}
	return os.WriteFile(filepath.Join(dataDir, "SHA256SUMS"), []byte(b.String()), 0o644)
}

var client = &http.Client{Timeout: 3 * time.Minute}

// get returns the file, from disk if it was already downloaded. A missing file is nil.
func get(url, as string) ([]byte, error) {
	path := filepath.Join(rawDir, as)
	if data, err := os.ReadFile(path); err == nil {
		return data, nil
	}
	time.Sleep(time.Second)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "arrival-times-exam/1.0")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, res.Status)
	}
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	fmt.Println("  downloaded", url)
	return data, os.WriteFile(path, data, 0o644)
}

func must(url, as string) ([]byte, error) {
	data, err := get(url, as)
	if err == nil && data == nil {
		err = fmt.Errorf("%s: not found", url)
	}
	return data, err
}

func day(s string) (int64, error) {
	t, err := time.Parse("2006-1-2", s)
	return t.Unix(), err
}

func xkcd() ([]arrival, error) {
	page, err := must("https://xkcd.com/archive/", "xkcd.html")
	if err != nil {
		return nil, err
	}
	var list []arrival
	for _, m := range regexp.MustCompile(`href="/(\d+)/" title="(\d+-\d+-\d+)"`).FindAllSubmatch(page, -1) {
		if n, _ := strconv.Atoi(string(m[1])); n <= 44 { // imported in bulk when the site opened
			continue
		}
		t, err := day(string(m[2]))
		if err != nil {
			return nil, err
		}
		list = append(list, arrival{t, "xkcd"})
	}
	return list, nil
}

func rust() ([]arrival, error) {
	file, err := must("https://static.rust-lang.org/manifests.txt", "rust-manifests.txt")
	if err != nil {
		return nil, err
	}
	var list []arrival
	for _, m := range regexp.MustCompile(`(?m)/dist/(\d+-\d+-\d+)/channel-rust-(nightly|beta|stable)\.toml$`).FindAllSubmatch(file, -1) {
		t, err := day(string(m[1]))
		if err != nil {
			return nil, err
		}
		if string(m[1]) >= "2016-04-08" { // the first month was opened to learn the format
			list = append(list, arrival{t, "rust:" + string(m[2])})
		}
	}
	return list, nil
}

func linux() ([]arrival, error) {
	repo := filepath.Join(rawDir, "linux.git")
	if _, err := os.Stat(repo); err != nil {
		for _, args := range [][]string{
			{"init", "-q", "--bare", repo},
			{"-C", repo, "fetch", "-q", "--depth=1", "--filter=tree:0", "--no-tags", "https://github.com/torvalds/linux.git", "refs/tags/v*:refs/tags/v*"},
		} {
			if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
				os.RemoveAll(repo)
				return nil, fmt.Errorf("git: %s", out)
			}
		}
	}
	out, err := exec.Command("git", "-C", repo, "for-each-ref", "--format=%(refname:short) %(taggerdate:unix)", "refs/tags").Output()
	if err != nil {
		return nil, err
	}
	var list []arrival
	for _, m := range regexp.MustCompile(`(?m)^v\d+\.\d+(?:\.\d+)?(-rc\d+)? (\d+)$`).FindAllSubmatch(out, -1) {
		t, err := strconv.ParseInt(string(m[2]), 10, 64)
		if err != nil {
			return nil, err
		}
		key := "linux:release"
		if len(m[1]) > 0 {
			key = "linux:rc"
		}
		list = append(list, arrival{t, key})
	}
	return list, nil
}

func unzip(data []byte) (io.ReadCloser, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	if len(z.File) != 1 {
		return nil, fmt.Errorf("expected one file in the zip, found %d", len(z.File))
	}
	return z.File[0].Open()
}

func pm25() ([]arrival, error) {
	seen := map[arrival]bool{}
	for _, year := range []string{"2023", "2024"} {
		data, err := must("https://aqs.epa.gov/aqsweb/airdata/daily_88101_"+year+".zip", "pm25-"+year+".zip")
		if err != nil {
			return nil, err
		}
		f, err := unzip(data)
		if err != nil {
			return nil, err
		}
		r := csv.NewReader(f)
		head, err := r.Read()
		if err != nil {
			return nil, err
		}
		col := map[string]int{}
		for i, h := range head {
			col[h] = i
		}
		for _, h := range []string{"State Code", "County Code", "Site Num", "POC", "Sample Duration", "Date Local"} {
			if _, ok := col[h]; !ok {
				return nil, fmt.Errorf("no column %q", h)
			}
		}
		for {
			row, err := r.Read()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			if d := row[col["Sample Duration"]]; d != "24 HOUR" && d != "1 HOUR" { // the third kind is an average of the second
				continue
			}
			t, err := day(row[col["Date Local"]])
			if err != nil {
				return nil, err
			}
			seen[arrival{t, "pm25:" + row[col["State Code"]] + "-" + row[col["County Code"]] + "-" + row[col["Site Num"]] + "-" + row[col["POC"]]}] = true
		}
		f.Close()
	}
	list := make([]arrival, 0, len(seen))
	for a := range seen {
		list = append(list, a)
	}
	return list, nil
}

func ecb() ([]arrival, error) {
	data, err := must("https://www.ecb.europa.eu/stats/eurofxref/eurofxref-hist.zip", "ecb.zip")
	if err != nil {
		return nil, err
	}
	f, err := unzip(data)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	var list []arrival
	for _, row := range rows[1:] {
		t, err := day(row[0])
		if err != nil {
			return nil, err
		}
		for i := 1; i < len(row) && i < len(rows[0]); i++ {
			if v, name := strings.TrimSpace(row[i]), strings.TrimSpace(rows[0][i]); name != "" && v != "" && v != "N/A" {
				list = append(list, arrival{t, "ecb:" + name})
			}
		}
	}
	return list, nil
}

// draw returns the names in a random order fixed by the seed.
func draw(names []string) []string {
	names = slices.Compact(slices.Sorted(slices.Values(names)))
	r := rand.New(rand.NewPCG(drawSeed, 0))
	r.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
	return names
}

func buoys() ([]arrival, error) {
	page, err := must("https://www.ndbc.noaa.gov/data/historical/stdmet/", "buoys.html")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, m := range regexp.MustCompile(`href="(\d{5})h2024\.txt\.gz"`).FindAllSubmatch(page, -1) { // five digits: the buoys of NDBC itself
		names = append(names, string(m[1]))
	}
	var list []arrival
	for _, id := range draw(names)[:drawCount] {
		data, err := must("https://www.ndbc.noaa.gov/data/historical/stdmet/"+id+"h2024.txt.gz", "buoy-"+id+".txt.gz")
		if err != nil {
			return nil, err
		}
		if err := eachLine(data, func(f []string) error {
			if len(f) < 5 || strings.HasPrefix(f[0], "#") {
				return nil
			}
			t, err := time.Parse("2006 01 02 15 04", strings.Join(f[:5], " "))
			list = append(list, arrival{t.Unix(), "buoy:" + id})
			return err
		}); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func weather() ([]arrival, error) {
	file, err := must("https://noaa-isd-pds.s3.amazonaws.com/isd-history.csv", "weather-stations.csv")
	if err != nil {
		return nil, err
	}
	rows, err := csv.NewReader(bytes.NewReader(file)).ReadAll()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, r := range rows[1:] {
		if len(r) == 11 && r[9] <= "20150101" && r[10] >= "20241231" && r[0]+"-"+r[1] != "725030-14732" { // the one opened to learn the format
			names = append(names, r[0]+"-"+r[1])
		}
	}
	var list []arrival
	found := 0
	for _, id := range draw(names) {
		if found == drawCount {
			break
		}
		data, err := get("https://noaa-isd-pds.s3.amazonaws.com/isd-lite/data/2024/"+id+"-2024.gz", "weather-"+id+".gz")
		if err != nil {
			return nil, err
		}
		if data == nil {
			continue
		}
		found++
		if err := eachLine(data, func(f []string) error {
			if len(f) < 4 {
				return nil
			}
			t, err := time.Parse("2006 01 02 15", strings.Join(f[:4], " "))
			list = append(list, arrival{t.Unix(), "weather:" + id})
			return err
		}); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func eachLine(gz []byte, f func(fields []string) error) error {
	z, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return err
	}
	lines := bufio.NewScanner(z)
	for lines.Scan() {
		if err := f(strings.Fields(lines.Text())); err != nil {
			return err
		}
	}
	return lines.Err()
}
