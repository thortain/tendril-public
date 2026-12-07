// brandassets generates the small-size vector mark and Windows PE resources.
// Run from the repository root. Original large artwork is preserved.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
	"golang.org/x/image/vector"
	"image"
	"image/color"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type shape struct{ fill, path string }

// Flat contours shared by the editable SVG and raster exports. Broad branches
// and clear terminal shapes keep the mark legible at small sizes.
var shapes = []shape{
	// Seven flat contours form one compact, connected USB trident.
	{"#3b9b51", "M 43 23 L 53 23 L 53 82 Q 53 88 48 88 Q 43 88 43 82 Z"},
	{"#3b9b51", "M 46 60 C 36 56 28 50 21 43 L 17 39 L 23 33 L 27 37 C 33 43 39 47 48 50 Z"},
	{"#3b9b51", "M 50 60 C 60 56 68 50 75 43 L 79 39 L 73 33 L 69 37 C 63 43 57 47 48 50 Z"},
	{"#3b9b51", "M 48 4 L 63 26 L 53 23 L 43 23 L 33 26 Z"},
	{"#3b9b51", "M 18 27 C 25 27 30 32 30 39 C 30 46 25 51 18 51 C 11 51 6 46 6 39 C 6 32 11 27 18 27 Z"},
	{"#3b9b51", "M 71 28 Q 71 26 73 26 L 89 26 Q 91 26 91 28 L 91 48 Q 91 50 89 50 L 73 50 Q 71 50 71 48 Z"},
	{"#a2df5b", "M 51 56 C 56 48 62 45 68 46 C 66 54 60 59 51 60 Z"},
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
func write(path string, b []byte) {
	must(os.MkdirAll(filepath.Dir(path), 0755))
	must(os.WriteFile(path, b, 0644))
}
func raster(size int) []byte {
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	scale := float32(size) / 96
	for _, s := range shapes {
		z := vector.NewRasterizer(size, size)
		tokens := strings.Fields(s.path)
		i := 0
		n := func() float32 { v, e := strconv.ParseFloat(tokens[i], 32); must(e); i++; return float32(v) * scale }
		for i < len(tokens) {
			op := tokens[i]
			i++
			switch op {
			case "M":
				x, y := n(), n()
				z.MoveTo(x, y)
			case "L":
				x, y := n(), n()
				z.LineTo(x, y)
			case "Q":
				x, y, a, b := n(), n(), n(), n()
				z.QuadTo(x, y, a, b)
			case "C":
				x, y, a, b, c, d := n(), n(), n(), n(), n(), n()
				z.CubeTo(x, y, a, b, c, d)
			case "Z":
				z.ClosePath()
			default:
				log.Fatal("unsupported vector operation: ", op)
			}
		}
		v, e := strconv.ParseUint(s.fill[1:], 16, 32)
		must(e)
		z.Draw(dst, dst.Bounds(), image.NewUniform(color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}), image.Point{})
	}
	var b bytes.Buffer
	must(png.Encode(&b, dst))
	return b.Bytes()
}
func assets() {
	svg := "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 96 96\"><title>Tendril small vine mark</title>"
	for _, s := range shapes {
		svg += fmt.Sprintf("<path fill=\"%s\" d=\"%s\"/>", s.fill, s.path)
	}
	write("assets/brand/tendril-small.svg", []byte(svg+"</svg>\n"))
	sizes := []int{16, 20, 24, 32, 48, 64, 128, 256}
	frames := [][]byte{}
	offset := 6 + 16*len(sizes)
	var ico bytes.Buffer
	must(binary.Write(&ico, binary.LittleEndian, []uint16{0, 1, uint16(len(sizes))}))
	for _, size := range sizes {
		p := raster(size)
		frames = append(frames, p)
		write(fmt.Sprintf("assets/brand/tendril-%d.png", size), p)
		ico.Write([]byte{byte(size), byte(size), 0, 0})
		must(binary.Write(&ico, binary.LittleEndian, []uint16{1, 32}))
		must(binary.Write(&ico, binary.LittleEndian, []uint32{uint32(len(p)), uint32(offset)}))
		offset += len(p)
	}
	for _, p := range frames {
		ico.Write(p)
	}
	write("assets/brand/tendril.ico", ico.Bytes())
	write("internal/presence/assets/tendril.ico", ico.Bytes())
	write("internal/presence/assets/tendril-32.png", raster(32))
	write("internal/presence/assets/tendril-128.png", raster(128))
	write("internal/dashboard/web/tendril-logo.png", raster(256))
	write("internal/dashboard/local/tendril-logo.png", raster(256))
	write("internal/dashboard/web/favicon.png", raster(32))
	write("internal/dashboard/local/favicon.png", raster(32))
}
func resources(arch, stamp string) {
	f, e := os.Open("assets/brand/tendril.ico")
	must(e)
	defer f.Close()
	ico, e := winres.LoadICO(f)
	must(e)
	names := map[string]string{"tendril": "Tendril CLI", "tendril-host": "Tendril Controller", "tendril-endpoint": "Tendril Agent", "tendril-mcp": "Tendril Agent Tools", "tendril-dashboard": "Tendril Dashboard", "tendril-tray": "Tendril", "tendril-enroll-csr": "Tendril Enrollment", "tendril-updater": "Tendril Update Service"}
	for name, description := range names {
		dir := filepath.Join("cmd", name)
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			continue
		}
		rs := winres.ResourceSet{}
		must(rs.SetIcon(winres.ID(1), ico))
		vi := version.Info{Type: version.App}
		for key, value := range map[string]string{version.ProductName: "Tendril", version.FileDescription: description, version.InternalName: name, version.OriginalFilename: name + ".exe", version.FileVersion: stamp, version.ProductVersion: stamp} {
			must(vi.Set(version.LangDefault, key, value))
		}
		rs.SetVersionInfo(vi)
		var b bytes.Buffer
		must(rs.WriteObject(&b, winres.Arch(arch)))
		write(filepath.Join(dir, "resources_windows_"+arch+".syso"), b.Bytes())
	}
}
func main() {
	res := flag.Bool("resources", false, "generate Windows resource objects only")
	arch := flag.String("arch", "amd64", "Windows architecture")
	stamp := flag.String("version", "0.1.0-dev", "file version")
	flag.Parse()
	if *res {
		resources(*arch, *stamp)
	} else {
		assets()
	}
}
