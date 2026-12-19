"""Field extraction for Brazilian business documents.

Everything here is regex + validation (check digits) so results are explainable
in the audit log. Values come back normalised: dates as ISO strings, amounts as
floats, CNPJ/CPF formatted.
"""

from __future__ import annotations

import re
import unicodedata
from datetime import date, timedelta
from typing import Any


def normalize(text: str) -> str:
    """Lowercase and strip accents, for keyword matching."""
    nfkd = unicodedata.normalize("NFKD", text.lower())
    return "".join(c for c in nfkd if not unicodedata.combining(c))


def only_digits(s: str) -> str:
    return re.sub(r"\D", "", s)


# --- CNPJ / CPF ---------------------------------------------------------------

def valid_cnpj(digits: str) -> bool:
    if len(digits) != 14 or len(set(digits)) == 1:
        return False
    nums = [int(d) for d in digits]
    for size in (12, 13):
        weights = [5, 4, 3, 2, 9, 8, 7, 6, 5, 4, 3, 2] if size == 12 else [6, 5, 4, 3, 2, 9, 8, 7, 6, 5, 4, 3, 2]
        total = sum(n * w for n, w in zip(nums[:size], weights))
        dv = 11 - total % 11
        if (0 if dv >= 10 else dv) != nums[size]:
            return False
    return True


def valid_cpf(digits: str) -> bool:
    if len(digits) != 11 or len(set(digits)) == 1:
        return False
    nums = [int(d) for d in digits]
    for size in (9, 10):
        total = sum(n * w for n, w in zip(nums[:size], range(size + 1, 1, -1)))
        dv = (total * 10) % 11 % 10
        if dv != nums[size]:
            return False
    return True


def fmt_cnpj(d: str) -> str:
    return f"{d[:2]}.{d[2:5]}.{d[5:8]}/{d[8:12]}-{d[12:]}"


def fmt_cpf(d: str) -> str:
    return f"{d[:3]}.{d[3:6]}.{d[6:9]}-{d[9:]}"


CNPJ_RE = re.compile(r"(?<!\d)\d{2}\.?\d{3}\.?\d{3}\s?/?\s?\d{4}\s?-?\s?\d{2}(?!\d)")
CPF_RE = re.compile(r"(?<![\d/.])\d{3}\.\d{3}\.\d{3}-\d{2}(?![\d/])|(?<!\d)\d{11}(?!\d)")


def find_cnpjs(text: str) -> list[tuple[str, int]]:
    """Valid CNPJs with their position, in order of appearance, deduplicated."""
    seen: dict[str, int] = {}
    for m in CNPJ_RE.finditer(text):
        d = only_digits(m.group())
        if valid_cnpj(d) and d not in seen:
            seen[d] = m.start()
    return [(fmt_cnpj(d), pos) for d, pos in seen.items()]


def find_cpfs(text: str) -> list[str]:
    masked = CNPJ_RE.sub(" ", text)
    out: list[str] = []
    for m in CPF_RE.finditer(masked):
        d = only_digits(m.group())
        if valid_cpf(d) and fmt_cpf(d) not in out:
            out.append(fmt_cpf(d))
    return out


# --- Dates ----------------------------------------------------------------------

DATE_RE = re.compile(r"(?<!\d)(\d{2})\s?[/.-]\s?(\d{2})\s?[/.-]\s?(\d{4})(?!\d)")


def parse_date(d: str, m: str, y: str) -> date | None:
    try:
        parsed = date(int(y), int(m), int(d))
    except ValueError:
        return None
    return parsed if 1990 <= parsed.year <= 2100 else None


def find_dates(text: str) -> list[tuple[date, int]]:
    out = []
    for m in DATE_RE.finditer(text):
        parsed = parse_date(*m.groups())
        if parsed:
            out.append((parsed, m.start()))
    return out


def date_after_label(text: str, norm: str, labels: list[str], window: int = 80) -> date | None:
    """First date within `window` chars after any of the labels (accent-insensitive)."""
    best: tuple[int, date] | None = None
    for label in labels:
        for lm in re.finditer(label, norm):
            chunk = text[lm.end(): lm.end() + window]
            dm = DATE_RE.search(chunk)
            if dm:
                parsed = parse_date(*dm.groups())
                if parsed and (best is None or lm.start() < best[0]):
                    best = (lm.start(), parsed)
                    break
    return best[1] if best else None


# --- Amounts --------------------------------------------------------------------

AMOUNT = r"(\d{1,3}(?:\.\d{3})*,\d{2}|\d+,\d{2})"
MONEY_RE = re.compile(r"R\$\s*" + AMOUNT)


def parse_amount(s: str) -> float:
    return round(float(s.replace(".", "").replace(",", ".")), 2)


TOTAL_LABELS = [
    r"valor total da nota", r"valor total do documento", r"valor total", r"total a pagar",
    r"valor do documento", r"valor cobrado", r"valor liquido", r"total liquido", r"valor a pagar",
    r"valor do servico", r"valor pago", r"total geral", r"importancia de", r"valor:",
]


def amount_after_label(text: str, norm: str, labels: list[str], window: int = 60) -> float | None:
    for label in labels:
        for lm in re.finditer(label, norm):
            chunk = text[lm.end(): lm.end() + window]
            am = re.search(AMOUNT, chunk)
            if am:
                value = parse_amount(am.group(1))
                if value > 0:
                    return value
    return None


# --- Boleto (linha digitável) ---------------------------------------------------

BOLETO_BANCARIO_RE = re.compile(
    r"(?<!\d)(\d{5})[.\s]?(\d{5})\s+(\d{5})[.\s]?(\d{6})\s+(\d{5})[.\s]?(\d{6})\s+(\d)\s+(\d{14})(?!\d)"
)
BOLETO_CONVENIO_RE = re.compile(
    r"(?<!\d)(\d{11})[-\s]?(\d)\s+(\d{11})[-\s]?(\d)\s+(\d{11})[-\s]?(\d)\s+(\d{11})[-\s]?(\d)(?!\d)"
)

FATOR_BASE_OLD = date(1997, 10, 7)
FATOR_BASE_NEW = date(2025, 2, 22)  # FEBRABAN reset: fator 1000 = 22/02/2025


def due_date_from_fator(fator: int, today: date | None = None) -> date | None:
    if fator == 0:
        return None
    today = today or date.today()
    candidates = [FATOR_BASE_OLD + timedelta(days=fator)]
    if fator >= 1000:
        candidates.append(FATOR_BASE_NEW + timedelta(days=fator - 1000))
    return min(candidates, key=lambda d: abs((d - today).days))


def parse_boleto(text: str) -> dict[str, Any]:
    m = BOLETO_BANCARIO_RE.search(text)
    if m:
        g = m.groups()
        linha = "".join(g)
        fator, valor = int(g[7][:4]), int(g[7][4:]) / 100
        out: dict[str, Any] = {
            "linha_digitavel": f"{g[0]}.{g[1]} {g[2]}.{g[3]} {g[4]}.{g[5]} {g[6]} {g[7]}",
            "banco": linha[:3],
        }
        due = due_date_from_fator(fator)
        if due:
            out["vencimento"] = due.isoformat()
        if valor > 0:
            out["valor_total"] = round(valor, 2)
        return out
    m = BOLETO_CONVENIO_RE.search(text)
    if m:
        g = m.groups()
        return {"linha_digitavel": " ".join(f"{g[i]}-{g[i + 1]}" for i in range(0, 8, 2))}
    return {}


# --- NF-e chave de acesso -------------------------------------------------------

CHAVE_RE = re.compile(r"(?<!\d)((?:\d{4}[\s.]?){10}\d{4})(?!\d)")


def chave_dv(first43: str) -> int:
    weights = [2, 3, 4, 5, 6, 7, 8, 9]
    total = sum(int(d) * weights[i % 8] for i, d in enumerate(reversed(first43)))
    dv = 11 - total % 11
    return 0 if dv >= 10 else dv


def parse_chave(text: str) -> dict[str, Any]:
    for m in CHAVE_RE.finditer(text):
        d = only_digits(m.group(1))
        if len(d) != 44 or chave_dv(d[:43]) != int(d[43]):
            continue
        out: dict[str, Any] = {
            "chave_acesso": " ".join(d[i:i + 4] for i in range(0, 44, 4)),
            "modelo": d[20:22],  # 55 NF-e, 65 NFC-e, 57 CT-e
            "serie": str(int(d[22:25])),
            "numero": str(int(d[25:34])),
        }
        if valid_cnpj(d[6:20]):
            out["cnpj_emissor"] = fmt_cnpj(d[6:20])
        return out
    return {}


# --- Issuer name ----------------------------------------------------------------

ISSUER_LABELS = [
    r"razao social", r"nome/razao social", r"emitente", r"beneficiario", r"cedente",
    r"prestador de servicos?", r"contratada", r"empregador", r"empresa", r"recebedor",
]
COMPANY_HINT = re.compile(r"\b(ltda|s\.?/?a\.?|eireli|me|epp|mei|s/s|cia)\b\.?", re.I)
NOISE = re.compile(r"^[\W\d_]+$")


TRAILING_LABEL = re.compile(r"\s+(cnpj|cpf|cnpj/cpf|cpf/cnpj|i\.?e\.?|inscri[cç][aã]o|endere[cç]o|ag[eê]ncia)\b.*$", re.I)


def clean_name(s: str) -> str:
    s = re.sub(r"\s+", " ", s).strip(" :-–|\t")
    s = CNPJ_RE.sub("", s)
    s = TRAILING_LABEL.sub("", s).strip(" :-–|,")
    return s[:80]


def find_issuer(text: str, norm: str, cnpj_pos: int | None) -> str | None:
    lines = text.splitlines()
    norm_lines = normalize(text).splitlines()
    # 1. "Razão social: ACME LTDA" style, value on the same or the next line.
    for label in ISSUER_LABELS:
        for i, nl in enumerate(norm_lines):
            lm = re.search(r"\b" + label + r"\b\s*[:\-]?\s*", nl)
            if not lm:
                continue
            same = clean_name(lines[i][lm.end():])
            if len(same) >= 3 and not NOISE.match(same):
                return same
            if i + 1 < len(lines):
                nxt = clean_name(lines[i + 1])
                if len(nxt) >= 3 and not NOISE.match(nxt):
                    return nxt
    # 2. A line that looks like a company name.
    for line in lines[:40]:
        if COMPANY_HINT.search(line) and len(line.strip()) <= 100:
            name = clean_name(line)
            if len(name) >= 3:
                return name
    # 3. The non-empty line right before the first CNPJ.
    if cnpj_pos is not None:
        before = [ln for ln in text[:cnpj_pos].splitlines() if clean_name(ln)]
        if before:
            name = clean_name(before[-1])
            if len(name) >= 3 and not NOISE.match(name):
                return name
    return None


NUMERO_RE = re.compile(r"\b(?:n[o°º]\.?|numero|nro\.?|num\.?)\s*(?:da nota|do documento|nf-?e?)?\s*[:.]?\s*(\d[\d.]{0,14})", re.I)


def extract_fields(text: str) -> dict[str, Any]:
    norm = normalize(text)
    fields: dict[str, Any] = {}

    cnpjs = find_cnpjs(text)
    if cnpjs:
        fields["cnpjs"] = [c for c, _ in cnpjs]
        fields["cnpj_emissor"] = cnpjs[0][0]
    cpfs = find_cpfs(text)
    if cpfs:
        fields["cpfs"] = cpfs

    # Structured identifiers win over loose heuristics.
    fields.update(parse_chave(text))
    boleto = parse_boleto(text)

    emissao = date_after_label(text, norm, [r"data de emissao", r"data da emissao", r"emissao", r"emitido em", r"data do documento"])
    vencimento = date_after_label(text, norm, [r"data de vencimento", r"vencimento", r"vence em", r"pagavel ate"])
    if emissao:
        fields["data_emissao"] = emissao.isoformat()
    if vencimento:
        fields["vencimento"] = vencimento.isoformat()
    elif "vencimento" in boleto:
        fields["vencimento"] = boleto["vencimento"]
    if "data_emissao" not in fields and "vencimento" not in fields:
        dates = find_dates(text)
        if dates:
            fields["data_emissao"] = dates[0][0].isoformat()

    total = amount_after_label(text, norm, TOTAL_LABELS)
    if total is None and "valor_total" in boleto:
        total = boleto["valor_total"]
    if total is None:
        amounts = [parse_amount(a) for a in MONEY_RE.findall(text)]
        if amounts:
            total = max(amounts)
    if total:
        fields["valor_total"] = total

    for k in ("linha_digitavel", "banco"):
        if k in boleto:
            fields[k] = boleto[k]

    if "numero" not in fields:
        nm = NUMERO_RE.search(norm)
        if nm:
            fields["numero"] = nm.group(1).strip(".").replace(".", "")

    cnpj_pos = None
    if "cnpj_emissor" in fields:
        target = only_digits(fields["cnpj_emissor"])
        cnpj_pos = next((pos for c, pos in cnpjs if only_digits(c) == target), None)
    issuer = find_issuer(text, norm, cnpj_pos)
    if issuer:
        fields["emissor"] = issuer
    return fields
