import hashlib
import logging
import os
import re
import threading
from collections import OrderedDict
from typing import Callable

logger = logging.getLogger("ai_worker.translator")

TRANSLATION_NOTE_AR = (
    "ترجمة آلية استرشادية — تأكد من النشرة الأصلية أو الصيدلي قبل الاستخدام."
)

AGE_CATEGORY_AR = {
    "Infants": "الرضع",
    "Children": "الأطفال",
    "Adolescents": "المراهقون",
    "Adults": "البالغون",
    "Elderly": "كبار السن",
    "General": "جرعة عامة",
}

MAX_CACHE_SIZE = 2048
GOOGLE_MAX_CHUNK_CHARS = 3800
MYMEMORY_MAX_CHUNK_CHARS = 450

_cache_lock = threading.Lock()
_lru_cache: OrderedDict[str, str] = OrderedDict()

# Leading attribution tag like "[Acetaminophen] ..." or "[Ref: Brand] ..."
_LEADING_TAG_RE = re.compile(r"^\s*(\[(?:Ref:[^\]]+|[A-Za-z][A-Za-z0-9\s\-/]+)\])\s*")

# Protect numbers + clinical units/acronyms inside the text body.
_PROTECTED_PATTERN = re.compile(
    r"(\b(?:eGFR|GFR|CrCl|AUC|HbA1c|INR|BP|FDA|WHO)\b)"
    r"|(\b\d+(?:[.,]\d+)?\s*(?:/\s*\d+(?:[.,]\d+)?)?\s*(?:mL/min(?:/1\.73\s*m2)?|mg/kg|mg/mL|mg/ml|mcg/kg|mg|ml|mL|mcg|gm|g|kg|IU|units?|%|hours?|hrs?|minutes?|mins?|days?|weeks?|months?|years?|times\s+daily)\b)",
    flags=re.IGNORECASE,
)


def _text_hash(text: str) -> str:
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def _has_arabic(text: str) -> bool:
    return bool(re.search(r"[\u0600-\u06FF]", text or ""))


def _is_valid_arabic_translation(source: str, candidate: str) -> bool:
    if not candidate:
        return False
    cand = candidate.strip()
    if not cand or cand == source.strip():
        return False
    if not _has_arabic(cand):
        return False
    return True


def _lru_get(key: str) -> str | None:
    with _cache_lock:
        val = _lru_cache.get(key)
        if val is not None:
            _lru_cache.move_to_end(key)
        return val


def _lru_set(key: str, value: str) -> None:
    with _cache_lock:
        _lru_cache[key] = value
        _lru_cache.move_to_end(key)
        while len(_lru_cache) > MAX_CACHE_SIZE:
            _lru_cache.popitem(last=False)


def _db_cache_get(db_conn_fn: Callable | None, key: str) -> str | None:
    if db_conn_fn is None:
        return None
    try:
        with db_conn_fn() as conn:
            with conn.cursor() as cur:
                cur.execute(
                    "SELECT translated_ar FROM translations_cache WHERE text_hash = %s LIMIT 1",
                    (key,),
                )
                row = cur.fetchone()
                if row and _has_arabic(row[0]):
                    return row[0]
                return None
    except Exception as exc:
        logger.warning("translations_cache read failed: %s", exc)
        return None


def _db_cache_set(db_conn_fn: Callable | None, key: str, source_text: str, translated: str) -> None:
    if db_conn_fn is None or not _is_valid_arabic_translation(source_text, translated):
        return
    try:
        with db_conn_fn() as conn:
            with conn.cursor() as cur:
                cur.execute(
                    """
                    INSERT INTO translations_cache (text_hash, source_text, translated_ar)
                    VALUES (%s, %s, %s)
                    ON CONFLICT (text_hash) DO NOTHING
                    """,
                    (key, source_text, translated),
                )
    except Exception as exc:
        logger.warning("translations_cache write failed: %s", exc)


def _protect_terms(text: str) -> tuple[str, dict[str, str]]:
    tokens: dict[str, str] = {}

    def _repl(match: re.Match) -> str:
        placeholder = f"[[U{len(tokens)}]]"
        tokens[placeholder] = match.group(0)
        return placeholder

    protected = _PROTECTED_PATTERN.sub(_repl, text)
    return protected, tokens


def _restore_terms(text: str, tokens: dict[str, str]) -> str:
    restored = text
    for placeholder, original in tokens.items():
        if placeholder in restored:
            restored = restored.replace(placeholder, original)
            continue
        idx = placeholder.strip("[]")
        relaxed = re.compile(rf"\[\s*\[\s*{re.escape(idx)}\s*\]\s*\]", flags=re.IGNORECASE)
        restored = relaxed.sub(original, restored)
    return restored


def _split_chunks(text: str, max_len: int) -> list[str]:
    if len(text) <= max_len:
        return [text]
    chunks: list[str] = []
    current: list[str] = []
    current_len = 0
    for segment in re.split(r"(\n+|(?<=[.!?])\s+)", text):
        if not segment:
            continue
        if current_len + len(segment) > max_len and current:
            chunks.append("".join(current))
            current = [segment]
            current_len = len(segment)
        else:
            current.append(segment)
            current_len += len(segment)
    if current:
        chunks.append("".join(current))

    # Hard-split any single segment that still exceeds max_len.
    final_chunks: list[str] = []
    for ch in chunks:
        if len(ch) <= max_len:
            final_chunks.append(ch)
        else:
            for i in range(0, len(ch), max_len):
                final_chunks.append(ch[i : i + max_len])
    return final_chunks


def _translate_with_google(text: str) -> str:
    from deep_translator import GoogleTranslator

    translator = GoogleTranslator(source="en", target="ar")
    parts = _split_chunks(text, GOOGLE_MAX_CHUNK_CHARS)
    out_parts: list[str] = []
    for part in parts:
        stripped = part.strip()
        if not stripped:
            out_parts.append(part)
            continue
        out = translator.translate(stripped)
        if not out:
            raise RuntimeError("GoogleTranslator returned empty response")
        out_parts.append(out)
    return " ".join(p for p in out_parts if p).strip()


def _translate_with_mymemory(text: str) -> str:
    from deep_translator import MyMemoryTranslator

    translator = MyMemoryTranslator(source="en-US", target="ar-EG")
    parts = _split_chunks(text, MYMEMORY_MAX_CHUNK_CHARS)
    out_parts: list[str] = []
    for part in parts:
        stripped = part.strip()
        if not stripped:
            out_parts.append(part)
            continue
        out = translator.translate(stripped)
        if not out:
            raise RuntimeError("MyMemoryTranslator returned empty response")
        out_parts.append(out)
    return " ".join(p for p in out_parts if p).strip()


def _translate_line(line: str) -> str:
    stripped = line.strip()
    if not stripped:
        return line

    # Keep leading attribution tag like "[Acetaminophen]" pinned to the start.
    prefix_tag = ""
    body = stripped
    tag_match = _LEADING_TAG_RE.match(stripped)
    if tag_match:
        prefix_tag = tag_match.group(1)
        body = stripped[tag_match.end() :].strip()
        if not body:
            return prefix_tag

    if _has_arabic(body) and not re.search(r"[A-Za-z]{4,}", body):
        return f"{prefix_tag} {body}".strip()

    protected, tokens = _protect_terms(body)

    providers = (
        ("GoogleTranslator", _translate_with_google),
        ("MyMemoryTranslator", _translate_with_mymemory),
    )

    for provider_name, fn in providers:
        try:
            raw_translated = fn(protected)
            restored = _restore_terms(raw_translated, tokens).strip()
            if _is_valid_arabic_translation(body, restored):
                return f"{prefix_tag} {restored}".strip() if prefix_tag else restored
            logger.warning(
                "Translation provider '%s' returned unchanged or non-Arabic text (len=%d)",
                provider_name,
                len(body),
            )
        except Exception as exc:
            logger.warning(
                "Translation provider '%s' failed (len=%d): %s",
                provider_name,
                len(body),
                exc,
            )

    # All providers failed: return exact untouched original line (no corrupted tags/placeholders).
    return stripped


def translate_to_arabic(
    text: str | None,
    db_conn_fn: Callable | None = None,
) -> str:
    if not text:
        return ""
    cleaned = str(text).strip()
    if not cleaned:
        return ""
    if _has_arabic(cleaned) and not re.search(r"[A-Za-z]{4,}", cleaned):
        return cleaned

    if os.getenv("DISABLE_AR_TRANSLATION", "").strip().lower() in {"1", "true", "yes"}:
        return cleaned

    key = _text_hash(cleaned)
    cached = _lru_get(key)
    if cached is not None and _is_valid_arabic_translation(cleaned, cached):
        return cached

    db_cached = _db_cache_get(db_conn_fn, key)
    if db_cached is not None and _is_valid_arabic_translation(cleaned, db_cached):
        _lru_set(key, db_cached)
        return db_cached

    try:
        lines = cleaned.splitlines()
        translated_lines = [_translate_line(ln) for ln in lines]
        combined = "\n".join(translated_lines).strip()

        if _is_valid_arabic_translation(cleaned, combined):
            _lru_set(key, combined)
            _db_cache_set(db_conn_fn, key, cleaned, combined)
            return combined

        logger.warning(
            "All translation providers failed or returned non-Arabic text; returning exact original English (len=%d)",
            len(cleaned),
        )
        return cleaned
    except Exception as exc:
        logger.warning("Unexpected translation error; returning exact original English: %s", exc)
        return cleaned


def translate_dosages_to_arabic(
    dosages: list[dict] | None,
    db_conn_fn: Callable | None = None,
) -> list[dict]:
    if not dosages:
        return []
    result: list[dict] = []
    for d in dosages:
        age_cat = d.get("age_category") or "General"
        age_group_ar = AGE_CATEGORY_AR.get(age_cat, age_cat)
        age_desc = d.get("age_description") or ""
        instr = d.get("instruction") or ""
        max_daily = d.get("max_daily_dose") or ""

        result.append(
            {
                "age_category": age_cat,
                "age_group_ar": age_group_ar,
                "age_description": age_desc,
                "age_description_ar": translate_to_arabic(age_desc, db_conn_fn) if age_desc else "",
                "instructions_ar": translate_to_arabic(instr, db_conn_fn) if instr else "",
                "max_daily_ar": translate_to_arabic(max_daily, db_conn_fn) if max_daily else "",
            }
        )
    return result
