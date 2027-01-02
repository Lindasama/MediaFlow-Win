package transfer

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

// Read only IDs on the work itself. Emby also writes tmdbid under each actor.
func matchWorkNFO(raw []byte, r database.Record) error {
	root := "tvshow"
	if r.MediaType == "movie" {
		root = "movie"
	}
	var doc struct {
		XMLName xml.Name
		TMDB    []string `xml:"tmdbid"`
		IDs     []struct {
			Type  string `xml:"type,attr"`
			Value string `xml:",chardata"`
		} `xml:"uniqueid"`
	}
	dec := xml.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&doc); err != nil {
		return err
	}
	for {
		token, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		switch v := token.(type) {
		case xml.Comment:
			continue
		case xml.CharData:
			if len(bytes.TrimSpace(v)) == 0 {
				continue
			}
		}
		return errors.New("NFO 包含多余内容")
	}
	if doc.XMLName.Local != root || r.MetadataID <= 0 || r.Provider == "" {
		return errors.New("NFO 类型与作品不符")
	}
	var ids []string
	if r.Provider == "tmdb" {
		ids = doc.TMDB
	}
	for _, id := range doc.IDs {
		if strings.EqualFold(strings.TrimSpace(id.Type), r.Provider) {
			ids = append(ids, id.Value)
		}
	}
	if len(ids) == 0 {
		return fmt.Errorf("NFO 缺少作品的 %s ID", r.Provider)
	}
	for _, id := range ids {
		if strings.TrimSpace(id) != strconv.Itoa(r.MetadataID) {
			return fmt.Errorf("NFO 作品 ID 与 %s #%d 不符", r.Provider, r.MetadataID)
		}
	}
	return nil
}

// A foreign sidecar is read-only. Recheck its stamp and work identity after
// the potentially long video copy, before publishing anything.
func (b *bundle) checkPreserved(r database.Record) error {
	if len(b.preserved) == 0 {
		return nil
	}
	name := "tvshow.nfo"
	if r.MediaType == "movie" {
		name = "movie.nfo"
	}
	path := filepath.Join(b.library, name)
	raw, err := parser.StateRead(path, 2<<20)
	if err == nil {
		err = matchWorkNFO(raw, r)
	}
	if err != nil {
		return fmt.Errorf("%w: 无法用 %s 核实已有元数据归属 (%v)", ErrConflict, path, err)
	}
	for _, f := range b.preserved {
		if _, err := checkStamp(f, nil); err != nil {
			return fmt.Errorf("%w: %v", ErrConflict, err)
		}
	}
	return nil
}
