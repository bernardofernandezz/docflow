"""Document classification by weighted keyword rules plus structural signals.

Rules are deliberately transparent: every decision ships its per-type scores to
the audit log, so an accountant can see why a file landed where it did. The
interface (classify(text, fields) -> Classification) is the seam to swap in an
ML model later without touching the Go side.
"""

from __future__ import annotations

import re
from dataclasses import dataclass
from typing import Any

from .fields import normalize

LABELS = {
    "nota_fiscal": "Nota fiscal",
    "boleto": "Boleto",
    "contrato": "Contrato",
    "recibo": "Recibo",
    "extrato_bancario": "Extrato bancário",
    "holerite": "Holerite",
    "comprovante_pagamento": "Comprovante de pagamento",
    "guia_imposto": "Guia de imposto",
    "outros": "Outros",
}

# (pattern, weight). Patterns run on lowercase, accent-free text.
RULES: dict[str, list[tuple[str, float]]] = {
    "nota_fiscal": [
        (r"\bdanfe\b", 5), (r"nota fiscal eletronica", 5), (r"\bnf-?e\b", 3), (r"\bnfs-?e\b", 4),
        (r"nota fiscal de servicos?", 5), (r"nota fiscal", 3), (r"chave de acesso", 3),
        (r"protocolo de autorizacao", 2), (r"\bcfop\b", 2), (r"\bncm\b", 1.5), (r"natureza da operacao", 2),
        (r"\bicms\b", 1), (r"destinatario", 1), (r"\biss(qn)?\b", 1), (r"tomador de servicos?", 2),
    ],
    "boleto": [
        (r"linha digitavel", 4), (r"pagavel em qualquer banco", 4), (r"nosso numero", 3),
        (r"beneficiario", 2), (r"\bcedente\b", 2), (r"\bsacado\b", 2), (r"pagador", 1.5),
        (r"ficha de compensacao", 3), (r"recibo do pagador", 3), (r"\bboleto\b", 3), (r"carteira", 1),
        (r"agencia\s*/\s*codigo", 2), (r"mora|juros", 0.5),
    ],
    "contrato": [
        (r"\bcontrato\b", 3), (r"clausula", 3), (r"contratante", 3), (r"contratad[ao]", 3),
        (r"\bdas partes\b|as partes", 2), (r"\bforo\b", 2), (r"rescisao", 1.5), (r"vigencia", 1.5),
        (r"testemunhas", 2), (r"locador|locatario", 3), (r"objeto do contrato|do objeto", 2),
        (r"firmam o presente", 3),
    ],
    "recibo": [
        (r"\brecibo\b", 4), (r"recebi\(?emos\)?", 4), (r"recebemos de", 4), (r"recebi de", 4),
        (r"a importancia de", 3), (r"referente a", 1), (r"dou plena quitacao|plena e geral quitacao", 3),
        (r"por ser verdade", 2),
    ],
    "extrato_bancario": [
        (r"\bextrato\b", 4), (r"saldo anterior", 4), (r"saldo (do dia|final|disponivel)", 3),
        (r"conta corrente", 2), (r"lancamentos", 2), (r"\bagencia\b", 1), (r"historico", 1),
        (r"periodo", 1), (r"credito|debito", 0.5),
    ],
    "holerite": [
        (r"holerite", 5), (r"contracheque|contra-cheque", 5), (r"recibo de pagamento de salario", 5),
        (r"demonstrativo de pagamento", 4), (r"proventos", 3), (r"vencimentos\s+descontos", 3),
        (r"salario base", 3), (r"\bfgts\b", 2), (r"\binss\b", 1.5), (r"\birrf\b", 1.5),
        (r"liquido a receber", 3), (r"\bcbo\b", 2), (r"admissao", 1),
    ],
    "comprovante_pagamento": [
        (r"comprovante de (pagamento|transferencia|pix)", 5), (r"comprovante", 2), (r"\bpix\b", 2),
        (r"\bted\b|\bdoc\b", 1.5), (r"transferencia realizada", 3), (r"autenticacao", 2),
        (r"id da transacao|identificador", 2), (r"pagamento (efetuado|realizado)", 3),
        (r"dados do (pagador|recebedor)", 2),
    ],
    "guia_imposto": [
        (r"\bdarf\b", 5), (r"documento de arrecadacao", 4), (r"\bgps\b", 2), (r"guia da previdencia", 5),
        (r"\bdas\b", 1.5), (r"simples nacional", 3), (r"codigo da receita", 4), (r"periodo de apuracao", 3),
        (r"\bgare\b|\bdae\b", 4), (r"\bfgts digital\b|\bgrf\b|\bgfd\b", 4), (r"receita federal", 2),
        (r"\bdarj\b|\bdare\b", 4),
    ],
}

COMPILED = {k: [(re.compile(p), w) for p, w in v] for k, v in RULES.items()}
MAX_HITS_PER_RULE = 3
MIN_SCORE = 3.0


@dataclass
class Classification:
    doc_type: str
    confidence: float
    scores: dict[str, float]

    @property
    def label(self) -> str:
        return LABELS[self.doc_type]


def keyword_scores(norm: str) -> dict[str, float]:
    scores: dict[str, float] = {}
    for doc_type, rules in COMPILED.items():
        score = 0.0
        for rx, weight in rules:
            hits = min(len(rx.findall(norm)), MAX_HITS_PER_RULE)
            # Square root: a word repeated many times adds less each time.
            score += weight * hits**0.5
        scores[doc_type] = score
    return scores


def add_structural_evidence(scores: dict[str, float], fields: dict[str, Any]) -> None:
    """A valid access key or barcode line is far stronger evidence than any keyword."""
    if fields.get("chave_acesso"):
        scores["nota_fiscal"] += 8
    linha = fields.get("linha_digitavel")
    if linha:
        if linha.startswith("8"):  # convênio barcode: taxes and utility bills
            scores["guia_imposto"] += 3
            scores["boleto"] += 4
        else:
            scores["boleto"] += 8


def classify(text: str, fields: dict[str, Any], filename: str = "") -> Classification:
    norm = normalize(text + "\n" + re.sub(r"[_\-.]+", " ", filename))
    scores = keyword_scores(norm)
    add_structural_evidence(scores, fields)

    ranked = sorted(scores.values(), reverse=True)
    top_type = max(scores, key=scores.__getitem__)
    top, runner_up = ranked[0], ranked[1]
    rounded = {k: round(v, 2) for k, v in scores.items()}
    if top < MIN_SCORE:
        return Classification("outros", round(0.5 - top / 10, 2), rounded)
    confidence = top / (top + runner_up + 2)
    return Classification(top_type, round(min(confidence, 0.99), 2), rounded)
