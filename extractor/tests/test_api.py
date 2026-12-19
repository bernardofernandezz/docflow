import io

import pymupdf as fitz
import pytest
from fastapi.testclient import TestClient
from PIL import Image, ImageDraw, ImageFont

from app.classify import classify
from app.main import app

client = TestClient(app)


def pdf_with_text(text: str) -> bytes:
    doc = fitz.open()
    page = doc.new_page()
    page.insert_text((50, 60), text, fontsize=11)
    data = doc.tobytes()
    doc.close()
    return data


def scanned_pdf(text: str) -> bytes:
    """A PDF with no text layer, only a picture of the text."""
    img = Image.new("L", (1700, 700), 255)
    draw = ImageDraw.Draw(img)
    try:
        font = ImageFont.truetype("DejaVuSans.ttf", 44)
    except OSError:
        font = ImageFont.load_default(size=44)
    draw.multiline_text((60, 60), text, fill=0, font=font, spacing=18)
    buf = io.BytesIO()
    img.save(buf, format="PNG")
    doc = fitz.open()
    page = doc.new_page(width=850, height=350)
    page.insert_image(page.rect, stream=buf.getvalue())
    data = doc.tobytes()
    doc.close()
    return data


def post(data: bytes, name: str, mime: str = "application/pdf"):
    return client.post("/extract", files={"file": (name, data, mime)})


@pytest.mark.parametrize(
    "text,expected",
    [
        ("CONTRATO DE LOCAÇÃO\nCLÁUSULA PRIMEIRA - DAS PARTES\nLOCADOR e LOCATÁRIO firmam o presente\n"
         "CLÁUSULA SEGUNDA - DO FORO\nTestemunhas:", "contrato"),
        ("RECIBO\nRecebi de Maria Souza a importância de R$ 500,00 referente ao aluguel.\n"
         "Por ser verdade, dou plena quitação.", "recibo"),
        ("EXTRATO DE CONTA CORRENTE\nAgência 1234 Conta 56789-0\nSALDO ANTERIOR 1.000,00\n"
         "Lançamentos do período\nSALDO FINAL 1.200,00", "extrato_bancario"),
        ("RECIBO DE PAGAMENTO DE SALÁRIO\nPROVENTOS  DESCONTOS\nSalário base 3.000,00\nINSS 270,00\n"
         "FGTS do mês 240,00\nLíquido a receber 2.730,00", "holerite"),
        ("Comprovante de transferência PIX\nTransferência realizada com sucesso\nID da transação E1234\n"
         "Dados do recebedor", "comprovante_pagamento"),
        ("DARF - Documento de Arrecadação de Receitas Federais\nCódigo da receita 0220\n"
         "Período de apuração 31/10/2026", "guia_imposto"),
        ("Lista de compras: pão, leite, café", "outros"),
    ],
)
def test_classify_types(text, expected):
    r = post(pdf_with_text(text), "doc.pdf")
    assert r.status_code == 200, r.text
    assert r.json()["doc_type"] == expected


def test_nota_fiscal_end_to_end():
    text = ("DANFE\nNOTA FISCAL ELETRÔNICA\nACME LTDA\nCNPJ 11.222.333/0001-81\n"
            "Natureza da operação: Venda  CFOP 5102\nData de emissão: 05/11/2026\n"
            "Valor total da nota R$ 1.234,56")
    body = post(pdf_with_text(text), "nf.pdf").json()
    assert body["doc_type"] == "nota_fiscal"
    assert body["doc_type_label"] == "Nota fiscal"
    assert body["confidence"] > 0.6
    assert body["ocr_used"] is False
    assert body["page_count"] == 1
    assert body["fields"]["valor_total"] == 1234.56
    assert body["fields"]["data_emissao"] == "2026-11-05"


def test_scanned_pdf_uses_ocr():
    body = post(scanned_pdf("RECIBO\nRecebi de Joao Silva\na importancia de R$ 750,00"), "scan.pdf").json()
    assert body["ocr_used"] is True
    assert body["doc_type"] == "recibo"
    assert body["fields"].get("valor_total") == 750.0


def test_rejects_garbage():
    r = post(b"not a real pdf at all", "x.pdf")
    assert r.status_code == 422


def test_filename_contributes_to_classification():
    assert classify("documento digitalizado", {}, "boleto_dezembro.pdf").doc_type == "boleto"
