"""Text extraction: PDF text layer first, Tesseract OCR for scanned pages and images."""

from __future__ import annotations

import io
import logging
import os
from dataclasses import dataclass
from functools import lru_cache

import pymupdf as fitz
import pytesseract
from PIL import Image

log = logging.getLogger(__name__)

# A page with less text than this is treated as scanned and sent to OCR.
MIN_TEXT_CHARS = int(os.getenv("OCR_MIN_TEXT_CHARS", "40"))
MAX_PAGES = int(os.getenv("MAX_PAGES", "50"))
OCR_DPI = int(os.getenv("OCR_DPI", "300"))


@dataclass
class Extracted:
    text: str
    page_count: int
    ocr_used: bool


@lru_cache(maxsize=1)
def ocr_lang() -> str:
    """Use the configured languages that Tesseract actually has installed."""
    wanted = os.getenv("OCR_LANG", "por+eng").split("+")
    try:
        available = set(pytesseract.get_languages(config=""))
    except Exception:  # tesseract missing: let OCR calls fail loudly later
        return "+".join(wanted)
    usable = [lang for lang in wanted if lang in available]
    if not usable:
        usable = ["eng"] if "eng" in available else sorted(available)[:1]
    if usable != wanted:
        log.warning("OCR languages %s unavailable, using %s", wanted, usable)
    return "+".join(usable)


def ocr_image(img: Image.Image) -> str:
    if img.mode not in ("RGB", "L"):
        img = img.convert("RGB")
    return pytesseract.image_to_string(img, lang=ocr_lang(), config="--psm 3")


def extract_pdf(data: bytes) -> Extracted:
    doc = fitz.open(stream=data, filetype="pdf")
    try:
        if doc.needs_pass:
            raise ValueError("PDF protegido por senha")
        parts: list[str] = []
        ocr_used = False
        for i, page in enumerate(doc):
            if i >= MAX_PAGES:
                break
            text = page.get_text("text", sort=True)
            if len(text.strip()) < MIN_TEXT_CHARS:
                pix = page.get_pixmap(dpi=OCR_DPI, colorspace=fitz.csGRAY)
                img = Image.frombytes("L", (pix.width, pix.height), pix.samples)
                ocr_text = ocr_image(img)
                if len(ocr_text.strip()) > len(text.strip()):
                    text = ocr_text
                    ocr_used = True
            parts.append(text)
        return Extracted(text="\n\f\n".join(parts), page_count=doc.page_count, ocr_used=ocr_used)
    finally:
        doc.close()


def extract_image(data: bytes) -> Extracted:
    img = Image.open(io.BytesIO(data))
    parts = []
    frames = getattr(img, "n_frames", 1)  # multi-page TIFF
    for i in range(min(frames, MAX_PAGES)):
        img.seek(i)
        parts.append(ocr_image(img.copy()))
    return Extracted(text="\n\f\n".join(parts), page_count=frames, ocr_used=True)


def extract(data: bytes, mime_type: str) -> Extracted:
    if mime_type == "application/pdf" or data[:5] == b"%PDF-":
        return extract_pdf(data)
    if mime_type.startswith("image/"):
        return extract_image(data)
    raise ValueError(f"tipo não suportado: {mime_type}")
