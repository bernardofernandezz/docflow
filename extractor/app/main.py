"""HTTP service called by the Go worker: POST /extract with a file, get JSON back."""

from __future__ import annotations

import logging
import os
import time

from fastapi import FastAPI, File, HTTPException, UploadFile

from .classify import classify
from .fields import extract_fields
from .text import extract, ocr_lang

logging.basicConfig(level=os.getenv("LOG_LEVEL", "INFO"), format="%(asctime)s %(levelname)s %(name)s %(message)s")
log = logging.getLogger("extractor")

MAX_BYTES = int(os.getenv("MAX_UPLOAD_MB", "50")) * 1024 * 1024
EXCERPT_CHARS = 4000

app = FastAPI(title="DocFlow Extractor", version="0.1.0")


@app.get("/health")
def health() -> dict:
    return {"status": "ok", "ocr_lang": ocr_lang()}


@app.post("/extract")
def extract_endpoint(file: UploadFile = File(...)) -> dict:
    # Sync handler: FastAPI runs it in a thread pool, so OCR doesn't block the loop.
    data = file.file.read(MAX_BYTES + 1)
    if len(data) > MAX_BYTES:
        raise HTTPException(413, "arquivo muito grande")
    if not data:
        raise HTTPException(400, "arquivo vazio")

    started = time.perf_counter()
    try:
        ex = extract(data, file.content_type or "")
    except ValueError as e:
        raise HTTPException(422, str(e)) from e
    except Exception as e:  # corrupt files, decoder errors
        log.exception("extraction failed for %s", file.filename)
        raise HTTPException(422, f"não foi possível ler o arquivo: {e}") from e

    fields = extract_fields(ex.text)
    result = classify(ex.text, fields, file.filename or "")
    log.info(
        "extracted %s: type=%s conf=%.2f pages=%d ocr=%s in %.0fms",
        file.filename, result.doc_type, result.confidence, ex.page_count, ex.ocr_used,
        (time.perf_counter() - started) * 1000,
    )
    return {
        "doc_type": result.doc_type,
        "doc_type_label": result.label,
        "confidence": result.confidence,
        "scores": result.scores,
        "page_count": ex.page_count,
        "ocr_used": ex.ocr_used,
        "text_excerpt": ex.text[:EXCERPT_CHARS],
        "fields": fields,
    }
