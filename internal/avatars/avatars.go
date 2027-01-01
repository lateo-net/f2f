// Package avatars slices the embedded 4×4 portrait sheets into small profile pictures.
// The client serves those pictures on the local settings page. A chosen face is
// reduced again before it is stored, the same way an uploaded avatar is.
package avatars

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"

	"f2f/internal/imageutil"
)

const (
	// gridSide is the number of portraits on one side of a sheet.
	gridSide = 4
	// FacesPerSheet is the number of portraits on one sheet.
	FacesPerSheet = gridSide * gridSide
	// alphaMin ignores near-transparent speckles around a portrait.
	alphaMin = 16
	// maxSheetEdge rejects a sheet whose side is larger than this.
	maxSheetEdge = 2048
	// minSheetEdge rejects a sheet too small to hold 16 portraits.
	minSheetEdge = 256
	// maxSheets caps how many grids the client will offer.
	maxSheets = 32
	// maxSheetBytes rejects a sheet larger than the image decoder input cap.
	maxSheetBytes = imageutil.MaxInput
)

// Sheet is one embedded grid offered in the settings page.
type Sheet struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Faces int    `json:"faces"`
}

// Face is one reduced portrait cut from a sheet.
type Face struct {
	Format string
	Pixels []byte
}

// knownSheets lists the grids in display order, with the locale key of each title.
// A new PNG that is not in this list is still offered, after these sheets.
var knownSheets = []Sheet{
	{ID: "history-fr", Title: "avatar_sheet_history"},
	{ID: "monuments-fr", Title: "avatar_sheet_monuments"},
	{ID: "catholicism-fr", Title: "avatar_sheet_catholicism"},
	{ID: "paintings-fr", Title: "avatar_sheet_paintings"},
	{ID: "sports-fr", Title: "avatar_sheet_sports"},
	{ID: "territories-fr", Title: "avatar_sheet_territories"},
	{ID: "girls-fr", Title: "avatar_sheet_girls"},
	{ID: "army-fr", Title: "avatar_sheet_army"},
	{ID: "arts-fr", Title: "avatar_sheet_arts"},
	{ID: "discoveries-fr", Title: "avatar_sheet_discoveries"},
	{ID: "animals-fr", Title: "avatar_sheet_animals"},
	{ID: "birds-fr", Title: "avatar_sheet_birds"},
	{ID: "canids-fr", Title: "avatar_sheet_canids"},
	{ID: "felinids-fr", Title: "avatar_sheet_felinids"},
	{ID: "marsupials-fr", Title: "avatar_sheet_marsupials"},
	{ID: "mustelids-fr", Title: "avatar_sheet_mustelids"},
	{ID: "rodents-fr", Title: "avatar_sheet_rodents"},
	{ID: "marine-fr", Title: "avatar_sheet_marine"},
	{ID: "river-fr", Title: "avatar_sheet_river"},
	{ID: "plants-fr", Title: "avatar_sheet_plants"},
	{ID: "trees-fr", Title: "avatar_sheet_trees"},
	{ID: "food-fr_1", Title: "avatar_sheet_food_1"},
	{ID: "food-fr_2", Title: "avatar_sheet_food_2"},
}

var (
	loadOnce sync.Once
	loadErr  error
	sheets   []Sheet
	files    map[string]string

	faceMu sync.Mutex
	faces  = map[string]Face{}
	ready  = map[string]bool{}
)

// Catalog returns the sheets compiled into this client.
// The pictures themselves are cut later, when the settings page asks for a face.
func Catalog() ([]Sheet, error) {
	loadOnce.Do(loadCatalog)
	if loadErr != nil {
		return nil, loadErr
	}
	out := make([]Sheet, len(sheets))
	copy(out, sheets)
	return out, nil
}

// LookupFace returns one reduced portrait.
// id is a sheet id from Catalog, and n is the face index from 0 to FacesPerSheet-1,
// left to right and top to bottom.
func LookupFace(id string, n int) (Face, error) {
	if _, err := Catalog(); err != nil {
		return Face{}, err
	}
	if n < 0 || n >= FacesPerSheet || !sheetID(id) {
		return Face{}, errors.New("avatar inconnu")
	}
	if _, ok := files[id]; !ok {
		return Face{}, errors.New("avatar inconnu")
	}
	faceMu.Lock()
	defer faceMu.Unlock()
	if !ready[id] {
		if err := sliceSheetLocked(id); err != nil {
			return Face{}, err
		}
	}
	face, ok := faces[faceKey(id, n)]
	if !ok {
		return Face{}, errors.New("avatar inconnu")
	}
	return face, nil
}

// loadCatalog reads the embedded PNG names and keeps those that look like sheets.
func loadCatalog() {
	entries, err := fs.ReadDir(Sheets, ".")
	if err != nil {
		loadErr = err
		return
	}
	found := map[string]string{}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(strings.ToLower(name), ".png") {
			continue
		}
		id := strings.TrimSuffix(name, path.Ext(name))
		if !sheetID(id) {
			continue
		}
		if err := checkSheetFile(name); err != nil {
			loadErr = fmt.Errorf("%s: %w", name, err)
			return
		}
		found[id] = name
	}
	if len(found) == 0 {
		loadErr = errors.New("aucune grille d'avatars")
		return
	}
	if len(found) > maxSheets {
		loadErr = errors.New("trop de grilles d'avatars")
		return
	}
	files = found
	seen := map[string]bool{}
	for _, known := range knownSheets {
		if _, ok := found[known.ID]; !ok {
			continue
		}
		sheets = append(sheets, Sheet{ID: known.ID, Title: known.Title, Faces: FacesPerSheet})
		seen[known.ID] = true
	}
	var extra []string
	for id := range found {
		if !seen[id] {
			extra = append(extra, id)
		}
	}
	sort.Strings(extra)
	for _, id := range extra {
		sheets = append(sheets, Sheet{ID: id, Title: id, Faces: FacesPerSheet})
	}
}

// checkSheetFile reads the PNG header and rejects a sheet the slicer cannot use.
func checkSheetFile(name string) error {
	raw, err := Sheets.ReadFile(name)
	if err != nil {
		return err
	}
	if len(raw) == 0 || len(raw) > maxSheetBytes {
		return errors.New("grille trop lourde")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return errors.New("PNG illisible")
	}
	if cfg.Width != cfg.Height || cfg.Width < minSheetEdge || cfg.Width > maxSheetEdge || cfg.Width%gridSide != 0 {
		return errors.New("grille 4×4 attendue")
	}
	return nil
}

// sliceSheetLocked cuts one sheet into FacesPerSheet reduced portraits.
// The caller holds faceMu.
func sliceSheetLocked(id string) error {
	name, ok := files[id]
	if !ok {
		return errors.New("avatar inconnu")
	}
	raw, err := Sheets.ReadFile(name)
	if err != nil {
		return err
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return errors.New("PNG illisible")
	}
	for n := 0; n < FacesPerSheet; n++ {
		crop, err := cropFace(img, n)
		if err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
		var buf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestCompression}
		if err := enc.Encode(&buf, crop); err != nil {
			return err
		}
		format, pixels, err := imageutil.ReencodeAvatar(buf.Bytes())
		if err != nil {
			return err
		}
		faces[faceKey(id, n)] = Face{Format: format, Pixels: pixels}
	}
	ready[id] = true
	return nil
}

// cropFace returns the square around portrait n.
// The sheets are not a plain 256-pixel cut: each circle sits in a band, with
// uneven padding, so the crop follows the opaque pixels of that band.
func cropFace(img image.Image, n int) (image.Image, error) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w != h || w < minSheetEdge || w%gridSide != 0 {
		return nil, errors.New("grille 4×4 attendue")
	}
	col, row := n%gridSide, n/gridSide
	band := w / gridSide
	x0 := b.Min.X + col*band
	y0 := b.Min.Y + row*band
	x1 := x0 + band
	y1 := y0 + band
	minx, miny, maxx, maxy := x1, y1, x0-1, y0-1
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if pixelAlpha(img, x, y) < alphaMin {
				continue
			}
			if x < minx {
				minx = x
			}
			if y < miny {
				miny = y
			}
			if x > maxx {
				maxx = x
			}
			if y > maxy {
				maxy = y
			}
		}
	}
	if maxx < minx || maxy < miny {
		return nil, errors.New("portrait vide")
	}
	side := maxx - minx + 1
	if hside := maxy - miny + 1; hside > side {
		side = hside
	}
	cx := (minx + maxx) / 2
	cy := (miny + maxy) / 2
	left := cx - side/2
	top := cy - side/2
	if left < x0 {
		left = x0
	}
	if top < y0 {
		top = y0
	}
	if left+side > x1 {
		left = x1 - side
	}
	if top+side > y1 {
		top = y1 - side
	}
	if left < x0 || top < y0 || side < 8 {
		return nil, errors.New("portrait trop petit")
	}
	dst := image.NewNRGBA(image.Rect(0, 0, side, side))
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			dst.Set(x, y, img.At(left+x, top+y))
		}
	}
	return dst, nil
}

// pixelAlpha returns the 8-bit alpha of one pixel.
func pixelAlpha(img image.Image, x, y int) uint8 {
	_, _, _, a := img.At(x, y).RGBA()
	return uint8(a >> 8)
}

// sheetID reports a file stem that can be named in a local URL.
func sheetID(id string) bool {
	if id == "" || len(id) > 48 {
		return false
	}
	for i, c := range id {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case (c == '-' || c == '_') && i > 0:
		default:
			return false
		}
	}
	return true
}

// faceKey is the cache key of one portrait.
func faceKey(id string, n int) string {
	return id + "/" + strconv.Itoa(n)
}
