package main

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func toolZipFiles(pathsCSV, output string) string {
	if pathsCSV == "" {
		return "error: paths is required (comma-separated list)"
	}
	if output == "" {
		return "error: output path is required"
	}
	if !strings.HasSuffix(output, ".zip") {
		output += ".zip"
	}
	if err := safePathGuard(output); err != nil {
		return "error: " + err.Error()
	}
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		return "error creating directory: " + err.Error()
	}

	zf, err := os.Create(output)
	if err != nil {
		return "error creating zip: " + err.Error()
	}
	defer zf.Close()

	w := zip.NewWriter(zf)
	defer w.Close()

	added := 0
	for _, p := range strings.Split(pathsCSV, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		n, err := zipAddPath(w, p, filepath.Dir(p))
		if err != nil {
			return fmt.Sprintf("error adding %s: %v", p, err)
		}
		added += n
	}
	return fmt.Sprintf("created %s (%d file(s))", output, added)
}

func zipAddPath(w *zip.Writer, path, base string) (int, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	if !info.IsDir() {
		return 1, zipAddFile(w, path, base)
	}
	count := 0
	_ = filepath.WalkDir(path, func(fpath string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if err := zipAddFile(w, fpath, base); err != nil {
			return err
		}
		count++
		return nil
	})
	return count, nil
}

func zipAddFile(w *zip.Writer, fpath, base string) error {
	rel, err := filepath.Rel(base, fpath)
	if err != nil {
		rel = filepath.Base(fpath)
	}
	f, err := os.Open(fpath)
	if err != nil {
		return err
	}
	defer f.Close()
	entry, err := w.Create(filepath.ToSlash(rel))
	if err != nil {
		return err
	}
	_, err = io.Copy(entry, f)
	return err
}

func toolUnzipFiles(archive, dest string) string {
	if archive == "" {
		return "error: archive path is required"
	}
	if dest == "" {
		dest = strings.TrimSuffix(archive, ".zip")
	}
	if err := safePathGuard(dest); err != nil {
		return "error: " + err.Error()
	}

	r, err := zip.OpenReader(archive)
	if err != nil {
		return "error opening zip: " + err.Error()
	}
	defer r.Close()

	extracted := 0
	for _, f := range r.File {
		outPath := filepath.Join(dest, filepath.FromSlash(f.Name))
		// Prevent zip-slip.
		if !strings.HasPrefix(outPath, filepath.Clean(dest)+string(os.PathSeparator)) {
			return fmt.Sprintf("error: unsafe path in zip: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(outPath, 0o755)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			return "error: " + err.Error()
		}
		out, err := os.Create(outPath)
		if err != nil {
			return "error: " + err.Error()
		}
		rc, _ := f.Open()
		_, _ = io.Copy(out, rc)
		rc.Close()
		out.Close()
		extracted++
	}
	return fmt.Sprintf("extracted %d file(s) to %s", extracted, dest)
}
