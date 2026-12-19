package naming

import (
	"sync"
	"testing"
	"time"
)

const defaultTemplate = "{tipo}/{ano}/{mes}/{data}_{tipo}_{emissor}_{valor}"

func TestBuild(t *testing.T) {
	received := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		tmpl string
		in   Input
		want string
	}{
		{
			name: "full nota fiscal",
			tmpl: defaultTemplate,
			in: Input{
				DocType: "nota_fiscal",
				Fields: map[string]any{
					"data_emissao": "2026-11-05",
					"emissor":      "ACME Comércio de Peças Ltda.",
					"valor_total":  1234.5,
				},
				OriginalName: "NF 123.PDF",
				ReceivedAt:   received,
			},
			want: "nota-fiscal/2026/11/2026-11-05_nota-fiscal_ACME-Comercio-de-Pecas-Ltda_1234,50.pdf",
		},
		{
			name: "missing fields collapse and date falls back to received",
			tmpl: defaultTemplate,
			in: Input{
				DocType:      "boleto",
				Fields:       map[string]any{},
				OriginalName: "scan",
				MimeType:     "image/jpeg",
				ReceivedAt:   received,
			},
			want: "boleto/2026/12/2026-12-01_boleto.jpg",
		},
		{
			name: "due date used when issue date is absent",
			tmpl: "{data}_{tipo}",
			in: Input{
				DocType:      "boleto",
				Fields:       map[string]any{"vencimento": "2027-01-10"},
				OriginalName: "b.pdf",
				ReceivedAt:   received,
			},
			want: "2027-01-10_boleto.pdf",
		},
		{
			name: "path traversal in fields is neutralised",
			tmpl: "{emissor}/{original}",
			in: Input{
				DocType:      "outros",
				Fields:       map[string]any{"emissor": "../../etc"},
				OriginalName: "../passwd.pdf",
				ReceivedAt:   received,
			},
			want: "etc/passwd.pdf",
		},
		{
			name: "empty template result falls back to original name",
			tmpl: "{emissor}",
			in: Input{
				DocType:      "outros",
				Fields:       map[string]any{},
				OriginalName: "Contrato Final (1).pdf",
			},
			want: "Contrato-Final-1.pdf",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Build(tt.tmpl, tt.in); got != tt.want {
				t.Errorf("Build() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestWithSuffix(t *testing.T) {
	if got := WithSuffix("a/b/c.pdf", 2); got != "a/b/c-2.pdf" {
		t.Errorf("got %q", got)
	}
}

func TestBuildIsSafeConcurrently(t *testing.T) {
	in := Input{DocType: "nota_fiscal", Fields: map[string]any{"emissor": "Comércio São João Ltda"}, OriginalName: "ação.pdf"}
	want := Build(defaultTemplate, in)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				if got := Build(defaultTemplate, in); got != want {
					t.Errorf("got %q, want %q", got, want)
					return
				}
			}
		}()
	}
	wg.Wait()
}
