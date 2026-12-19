from datetime import date

from app.fields import (
    FATOR_BASE_NEW,
    chave_dv,
    due_date_from_fator,
    extract_fields,
    valid_cnpj,
    valid_cpf,
)


def make_chave(cnpj: str = "11222333000181", numero: int = 4521) -> str:
    first43 = f"35" f"2611" f"{cnpj}" f"55" f"001" f"{numero:09d}" f"1" f"12345678"
    assert len(first43) == 43
    return first43 + str(chave_dv(first43))


def test_document_ids():
    assert valid_cnpj("11222333000181")
    assert not valid_cnpj("11222333000182")
    assert not valid_cnpj("11111111111111")
    assert valid_cpf("52998224725")
    assert not valid_cpf("52998224724")


def test_nota_fiscal_fields():
    chave = make_chave()
    grouped = " ".join(chave[i:i + 4] for i in range(0, 44, 4))
    text = f"""
    DANFE - Documento Auxiliar da Nota Fiscal Eletrônica
    ACME COMÉRCIO DE PEÇAS LTDA
    CNPJ: 11.222.333/0001-81
    CHAVE DE ACESSO
    {grouped}
    DESTINATÁRIO: Fulano de Tal  CPF 529.982.247-25
    DATA DA EMISSÃO: 05/11/2026
    VALOR TOTAL DA NOTA  R$ 1.234,56
    """
    f = extract_fields(text)
    assert f["cnpj_emissor"] == "11.222.333/0001-81"
    assert f["numero"] == "4521"
    assert f["serie"] == "1"
    assert f["chave_acesso"].replace(" ", "") == chave
    assert f["data_emissao"] == "2026-11-05"
    assert f["valor_total"] == 1234.56
    assert f["cpfs"] == ["529.982.247-25"]
    assert f["emissor"] == "ACME COMÉRCIO DE PEÇAS LTDA"


def test_boleto_linha_digitavel_gives_due_date_and_amount():
    due = date(2026, 12, 28)
    fator = 1000 + (due - FATOR_BASE_NEW).days
    linha = f"34191.79001 01043.510047 91020.150008 8 {fator:04d}0000089990"
    text = f"""
    Banco Itaú  341-7   {linha}
    Beneficiário: Imobiliária Lar Doce Lar Ltda   CNPJ 11.222.333/0001-81
    Pagável em qualquer banco até o vencimento
    """
    f = extract_fields(text)
    assert f["linha_digitavel"] == linha
    assert f["banco"] == "341"
    assert f["vencimento"] == "2026-12-28"
    assert f["valor_total"] == 899.90
    assert f["emissor"] == "Imobiliária Lar Doce Lar Ltda"


def test_fator_vencimento_picks_closest_cycle():
    # Fator 1000 is both 03/07/2000 (old base) and 22/02/2025 (new base).
    assert due_date_from_fator(1000, today=date(2026, 1, 1)) == date(2025, 2, 22)
    assert due_date_from_fator(1000, today=date(2000, 7, 1)) == date(2000, 7, 3)


def test_labelled_total_beats_largest_amount():
    text = "Subtotal R$ 9.999,00\nDesconto R$ 9.000,00\nValor total: R$ 999,00"
    assert extract_fields(text)["valor_total"] == 999.0


def test_no_false_positive_ids():
    f = extract_fields("Pedido 12345678901 de 2026, telefone (11) 99999-9999")
    assert "cpfs" not in f  # 12345678901 has invalid check digits
    assert "cnpjs" not in f
