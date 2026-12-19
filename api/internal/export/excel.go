// Package export writes document listings to Excel.
package export

import (
	"cmp"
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

type format int

const (
	plain format = iota
	dateTime
	date
	money
	percent
)

type column struct {
	title  string
	width  float64
	format format
	value  func(d store.Document) any
}

func field(d store.Document, k string) any {
	v, ok := d.Fields[k]
	if !ok || v == nil {
		return ""
	}
	return v
}

// moneyField returns valor_total as a number, also when it was stored as text.
func moneyField(d store.Document, k string) any {
	v := field(d, k)
	if s, ok := v.(string); ok && s != "" {
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return f
		}
	}
	return v
}

func yesNo(b bool) string {
	if b {
		return "Sim"
	}
	return "Não"
}

func dateField(d store.Document, k string) any {
	s, _ := d.Fields[k].(string)
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t
	}
	return ""
}

var columns = []column{
	{"Recebido em", 18, dateTime, func(d store.Document) any { return d.ReceivedAt.Local() }},
	{"Tipo", 22, plain, func(d store.Document) any { return cmp.Or(TypeLabels[d.DocType], d.DocType) }},
	{"Confiança", 11, percent, func(d store.Document) any { return d.Confidence }},
	{"Emissor", 34, plain, func(d store.Document) any { return field(d, "emissor") }},
	{"CNPJ emissor", 20, plain, func(d store.Document) any { return field(d, "cnpj_emissor") }},
	{"Número", 14, plain, func(d store.Document) any { return field(d, "numero") }},
	{"Data de emissão", 15, date, func(d store.Document) any { return dateField(d, "data_emissao") }},
	{"Vencimento", 13, date, func(d store.Document) any { return dateField(d, "vencimento") }},
	{"Valor total (R$)", 16, money, func(d store.Document) any { return moneyField(d, "valor_total") }},
	{"Chave de acesso / linha digitável", 50, plain, func(d store.Document) any {
		if v := field(d, "chave_acesso"); v != "" {
			return v
		}
		return field(d, "linha_digitavel")
	}},
	{"Arquivo", 50, plain, func(d store.Document) any { return d.StorageKey }},
	{"Nome original", 30, plain, func(d store.Document) any { return d.OriginalName }},
	{"Origem", 10, plain, func(d store.Document) any {
		if d.Source == "email" {
			return "E-mail"
		}
		return "Upload"
	}},
	{"Remetente", 30, plain, func(d store.Document) any { return d.EmailFrom }},
	{"Assunto", 40, plain, func(d store.Document) any { return d.EmailSubject }},
	{"Status", 12, plain, func(d store.Document) any { return statusLabels[d.Status] }},
	{"OCR", 6, plain, func(d store.Document) any { return yesNo(d.OCRUsed) }},
	{"ID", 38, plain, func(d store.Document) any { return d.ID }},
}

func WriteXLSX(w io.Writer, docs []store.Document) error {
	f := excelize.NewFile()
	defer f.Close()
	const sheet = "Documentos"
	f.SetSheetName("Sheet1", sheet)

	headerStyle, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"1F3A5F"}},
		Alignment: &excelize.Alignment{Vertical: "center"},
	})
	styles := cellStyles(f)

	sw, err := f.NewStreamWriter(sheet)
	if err != nil {
		return err
	}
	header := make([]any, len(columns))
	for i, c := range columns {
		if err := sw.SetColWidth(i+1, i+1, c.width); err != nil {
			return err
		}
		header[i] = excelize.Cell{StyleID: headerStyle, Value: c.title}
	}
	if err := sw.SetRow("A1", header, excelize.RowOpts{Height: 20}); err != nil {
		return err
	}
	for r, d := range docs {
		row := make([]any, len(columns))
		for i, c := range columns {
			row[i] = excelize.Cell{StyleID: styles[c.format], Value: c.value(d)}
		}
		cell, _ := excelize.CoordinatesToCellName(1, r+2)
		if err := sw.SetRow(cell, row); err != nil {
			return err
		}
	}
	if err := sw.Flush(); err != nil {
		return err
	}

	lastColumn, _ := excelize.ColumnNumberToName(len(columns))
	_ = f.AutoFilter(sheet, fmt.Sprintf("A1:%s%d", lastColumn, len(docs)+1), nil)
	_ = f.SetPanes(sheet, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
	return f.Write(w)
}

func cellStyles(f *excelize.File) map[format]int {
	custom := func(numFmt string) int {
		id, _ := f.NewStyle(&excelize.Style{CustomNumFmt: &numFmt})
		return id
	}
	const builtinPercent = 9
	percentStyle, _ := f.NewStyle(&excelize.Style{NumFmt: builtinPercent})
	return map[format]int{
		dateTime: custom("dd/mm/yyyy hh:mm"),
		date:     custom("dd/mm/yyyy"),
		money:    custom("#,##0.00"),
		percent:  percentStyle,
	}
}
