package llm

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/botnick/telegram-media-downloader/core-service/internal/modelfile"
)

// The program that runs a model here is llama.cpp's server (MIT), in the
// stable version 1.2.0. It is downloaded as its makers publish it. It finds
// out by itself what the processor can do, back to SSE 4.2.
const (
	build   = "b13368"
	program = "https://github.com/ggml-org/llama.cpp/releases/download/" + build + "/"
)

var programs = map[string]modelfile.File{
	"linux/amd64":   {Name: "llama-" + build + "-bin-ubuntu-x64.tar.gz", Size: 24501903, SHA256: "20bc773e5520fd593df1cd7f51d9845f4b7e565296fbda940db739727358ba83"},
	"linux/arm64":   {Name: "llama-" + build + "-bin-ubuntu-arm64.tar.gz", Size: 19904357, SHA256: "d8d87879ea308f4f3e6bfcd2ed2b913e39da20d1da890958607be6aa51494580"},
	"darwin/arm64":  {Name: "llama-" + build + "-bin-macos-arm64.tar.gz", Size: 17629551, SHA256: "615d610946ca893197d29d6fe4fced29db4a65aafc06c6883617902cdf8b066c"},
	"windows/amd64": {Name: "llama-" + build + "-bin-win-cpu-x64.zip", Size: 27446602, SHA256: "6ddc1b22f4d41c191097cb1474e6ccc64d76f006c2b178cb04c61e64cddc103f"},
	"windows/arm64": {Name: "llama-" + build + "-bin-win-cpu-arm64.zip", Size: 15285060, SHA256: "657c75770f99e64ad1be8714244af0889e68fa77cb12fc080867e497286c7598"},
}

// here is the program for this machine; false when there is none.
func here() (modelfile.File, bool) {
	f, ok := programs[runtime.GOOS+"/"+runtime.GOARCH]
	f.URL = program + f.Name
	return f, ok
}

const unpackedMost = 1 << 30

// unpack puts the files of an archive next to each other into a new folder.
// All of them are in one folder of the archive.
func unpack(archive, to string) (err error) {
	room, err := os.MkdirTemp(filepath.Dir(to), "unpack-")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(room)
		}
	}()
	if err := unpackInto(archive, room); err != nil {
		return err
	}
	if err := os.RemoveAll(to); err != nil {
		return err
	}
	return os.Rename(room, to)
}

// unpackInto has let go of the folder when it returns: Windows does not rename
// one that is open.
func unpackInto(archive, room string) error {
	root, err := os.OpenRoot(room)
	if err != nil {
		return err
	}
	defer root.Close()
	left := int64(unpackedMost)
	put := func(name string, from io.Reader, mode fs.FileMode) error {
		out, err := root.OpenFile(path.Base(name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600|mode&0o100)
		if err != nil {
			return err
		}
		n, err := io.Copy(out, io.LimitReader(from, left+1))
		if left -= n; err == nil && left < 0 {
			err = errors.New("the program is larger than it can be")
		}
		return errors.Join(err, out.Close())
	}
	if strings.HasSuffix(archive, ".zip") {
		return eachZip(archive, put)
	}
	return eachTar(archive, root, put)
}

func eachZip(archive string, put func(string, io.Reader, fs.FileMode) error) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		if !f.Mode().IsRegular() {
			continue
		}
		from, err := f.Open()
		if err != nil {
			return err
		}
		err = put(f.Name, from, 0o100)
		_ = from.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func eachTar(archive string, root *os.Root, put func(string, io.Reader, fs.FileMode) error) error {
	file, err := os.Open(archive) // #nosec G304 -- a fixed name in the app's data directory
	if err != nil {
		return err
	}
	defer file.Close()
	z, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	links := map[string]string{} // libfoo.so.1 -> libfoo.so.1.3.0
	for t := tar.NewReader(z); ; {
		h, err := t.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeReg:
			if err := put(h.Name, t, h.FileInfo().Mode()); err != nil {
				return err
			}
		case tar.TypeSymlink:
			links[path.Base(h.Name)] = path.Base(h.Linkname)
		}
	}
	for name, target := range links {
		if err := root.Symlink(target, name); err != nil {
			return err
		}
	}
	return nil
}
