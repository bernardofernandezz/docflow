// Package export writes document listings to Excel.
package export

import (
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/xuri/excelize/v2"

	"docflow/internal/store"
)

var TypeLabels = map[string]string{
	"nota_fiscal":           "Nota fiscal",
	"boleto":                "Boleto",
	"contrato":              "Contrato",
	"recibo":                "Recibo",
	"extrato_bancario":      "Extrato bancário",
	"holerite":              "Holerite",
	"comprovante_pagamento": "Comprovante de pagamento",
	"guia_imposto":          "Guia de imposto",
	"outros":                "Outros",
}

var statusLabels = map[string]string{
	"pending": "Pendente", "processing": "Processando", "processed": "Processado", "failed": "Falhou",
}

type column struct {
	title string
	width float64
	value func(d store.Document) any
}

func field(d store.Document, k string) any {
	v, ok := d.Fields[k]
	if !ok || v == nil {
		return ""
	}
	return v
}

func dateField(d store.Document, k string) any {
	s, _ := d.Fields[k].(string)
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t
	}
	return ""
}

var columns = []column{
	{"Recebido em", 18, func(d store.Document) any { return d.ReceivedAt.Local() }},
	{"Tipo", 22, func(d store.Document) any {
		if l, ok := TypeLabels[d.DocType]; ok {
			return l
		}
		return d.DocType
	}},
	{"Confiança", 11, func(d store.Document) any { return d.Confidence }},
	{"Emissor", 34, func(d store.Document) any { return field(d, "emissor") }},
	{"CNPJ emissor", 20, func(d store.Document) any { return field(d, "cnpj_emissor") }},
	{"Número", 14, func(d store.Document) any { return field(d, "numero") }},
	{"Data de emissão", 15, func(d store.Document) any { return dateField(d, "data_emissao") }},
	{"Vencimento", 13, func(d store.Document) any { return dateField(d, "vencimento") }},
	{"Valor total (R$)", 16, func(d store.Document) any { return field(d, "valor_total") }},
	{"Chave de acesso / linha digitável", 50, func(d store.Document) any {
		if v := field(d, "chave_acesso"); v != "" {
			return v
		}
		return field(d, "linha_digitavel")
	}},
	{"Arquivo", 50, func(d store.Document) any { return d.StorageKey }},
	{"Nome original", 30, func(d store.Document) any { return d.OriginalName }},
	{"Origem", 10, func(d store.Document) any {
		if d.Source == "email" {
			return "E-mail"
		}
		return "Upload"
	}},
	{"Remetente", 30, func(d store.Document) any { return d.EmailFrom }},
	{"Assunto", 40, func(d store.Document) any { return d.EmailSubject }},
	{"Status", 12, func(d store.Document) any { return statusLabels[d.Status] }},
	{"OCR", 6, func(d store.Document) any {
		if d.OCRUsed {
			return "Sim"
		}
		return "Não"
	}},
	{"ID", 38, func(d store.Document) any { return d.ID }},
}

func WriteXLSX(w io.Writer, docs []store.Document) error {
	f := excelize.NewFile()
	defer f.Close()
	const sheet = "Documentos"
	f.SetSheetName("Sheet1", sheet)

	header, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"1F3A5F"}},
		Alignment: &excelize.Alignment{Vertical: "center"},
	})
	dateTime, _ := f.NewStyle(&excelize.Style{CustomNumFmt: ptr("dd/mm/yyyy hh:mm")})
	date, _ := f.NewStyle(&excelize.Style{CustomNumFmt: ptr("dd/mm/yyyy")})
	moneyFmt, _ := f.NewStyle(&excelize.Style{CustomNumFmt: ptr(`#,##0.00`)})
	pct, _ := f.NewStyle(&excelize.Style{NumFmt: 9})

	sw, err := f.NewStreamWriter(sheet)
	if err != nil {
		return err
	}
	for i, c := range columns {
		if err := sw.SetColWidth(i+1, i+1, c.width); err != nil {
			return err
		}
	}
	row := make([]any, len(columns))
	for i, c := range columns {
		row[i] = excelize.Cell{StyleID: header, Value: c.title}
	}
	if err := sw.SetRow("A1", row, excelize.RowOpts{Height: 20}); err != nil {
		return err
	}
	for r, d := range docs {
		row := make([]any, len(columns))
		for i, c := range columns {
			v := c.value(d)
			cell := excelize.Cell{Value: v}
			switch {
			case i == 0:
				cell.StyleID = dateTime
			case c.title == "Data de emissão" || c.title == "Vencimento":
				cell.StyleID = date
			case c.title == "Valor total (R$)":
				cell.StyleID = moneyFmt
				if s, ok := v.(string); ok && s != "" {
					if fv, err := strconv.ParseFloat(s, 64); err == nil {
						cell.Value = fv
					}
				}
			case c.title == "Confiança":
				cell.StyleID = pct
			}
			row[i] = cell
		}
		axis, _ := excelize.CoordinatesToCellName(1, r+2)
		if err := sw.SetRow(axis, row); err != nil {
			return err
		}
	}
	if err := sw.Flush(); err != nil {
		return err
	}
	last, _ := excelize.ColumnNumberToName(len(columns))
	_ = f.AutoFilter(sheet, fmt.Sprintf("A1:%s%d", last, len(docs)+1), nil)
	_ = f.SetPanes(sheet, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
	return f.Write(w)
}

func ptr[T any](v T) *T { return &v }
