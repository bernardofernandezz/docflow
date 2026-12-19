// Package naming turns extracted document data into a tidy storage path.
//
// Templates use "/" for folders and these placeholders:
//
//	{tipo}     document type, e.g. nota-fiscal
//	{data}     issue date (falls back to due date, then received date), YYYY-MM-DD
//	{ano} {mes} {dia}   parts of {data}
//	{emissor}  issuer name
//	{cnpj}     issuer CNPJ, digits only
//	{valor}    total amount, e.g. 1234,56
//	{numero}   document number
//	{original} original file name without extension
//
// Placeholders without a value are dropped and the separators around them collapse,
// so "{data}_{tipo}_{emissor}" never yields "2026-01-05_boleto_".
package naming

import (
	"fmt"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

type Input struct {
	DocType      string
	Fields       map[string]any
	OriginalName string
	MimeType     string
	ReceivedAt   time.Time
}

var placeholder = regexp.MustCompile(`\{([a-z]+)\}`)

// Build returns the storage key (folders + file name with extension).
func Build(template string, in Input) string {
	values := tokens(in)
	var segments []string
	for _, seg := range strings.Split(template, "/") {
		s := placeholder.ReplaceAllStringFunc(seg, func(m string) string {
			return values[m[1:len(m)-1]]
		})
		s = tidy(s)
		if s != "" {
			segments = append(segments, s)
		}
	}
	if len(segments) == 0 {
		segments = []string{tidy(slug(stripExt(in.OriginalName), 80))}
	}
	if segments[len(segments)-1] == "" {
		segments[len(segments)-1] = "documento"
	}
	return path.Join(segments...) + Extension(in.OriginalName, in.MimeType)
}

// WithSuffix inserts "-n" before the extension: a/b.pdf -> a/b-2.pdf.
func WithSuffix(key string, n int) string {
	ext := path.Ext(key)
	return fmt.Sprintf("%s-%d%s", strings.TrimSuffix(key, ext), n, ext)
}

func Extension(name, mime string) string {
	if ext := strings.ToLower(path.Ext(name)); ext != "" && len(ext) <= 6 {
		return ext
	}
	switch mime {
	case "application/pdf":
		return ".pdf"
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/tiff":
		return ".tif"
	}
	return ""
}

func tokens(in Input) map[string]string {
	date := in.ReceivedAt
	for _, k := range []string{"data_emissao", "vencimento"} {
		if s, ok := in.Fields[k].(string); ok {
			if t, err := time.Parse("2006-01-02", s); err == nil {
				date = t
				break
			}
		}
	}
	v := map[string]string{
		"tipo":     slug(strings.ReplaceAll(in.DocType, "_", "-"), 40),
		"emissor":  slug(str(in.Fields["emissor"]), 40),
		"cnpj":     digits(str(in.Fields["cnpj_emissor"])),
		"numero":   slug(str(in.Fields["numero"]), 20),
		"valor":    money(in.Fields["valor_total"]),
		"original": slug(stripExt(in.OriginalName), 60),
	}
	if !date.IsZero() {
		v["data"] = date.Format("2006-01-02")
		v["ano"] = date.Format("2006")
		v["mes"] = date.Format("01")
		v["dia"] = date.Format("02")
	}
	return v
}

func str(v any) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func money(v any) string {
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case int:
		f = float64(x)
	case string:
		p, err := strconv.ParseFloat(x, 64)
		if err != nil {
			return ""
		}
		f = p
	default:
		return ""
	}
	if f <= 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		return ""
	}
	return strings.Replace(strconv.FormatFloat(f, 'f', 2, 64), ".", ",", 1)
}

func digits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

func stripExt(name string) string {
	return strings.TrimSuffix(path.Base(strings.ReplaceAll(name, "\\", "/")), path.Ext(name))
}


// slug keeps letters, digits, dots and commas; everything else becomes "-".
func slug(s string, max int) string {
	// Transformers are stateful, so build one per call: sharing it across
	// goroutines corrupts its buffers (and panics) under concurrent workers.
	s, _, _ = transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), s)
	var b strings.Builder
	dash := false
	for _, r := range s {
		switch {
		case r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == ',' || r == '.'):
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-.")
	if len(out) > max {
		out = strings.TrimRight(out[:max], "-.")
	}
	return out
}

var runOfSeparators = regexp.MustCompile(`([_-])[_-]+`)

func tidy(s string) string {
	s = runOfSeparators.ReplaceAllString(s, "$1")
	return strings.Trim(s, "_-. ")
}
