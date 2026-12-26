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
MAX_CHUNK_CHARS = 3800

_cache_lock = threading.Lock()
_lru_cache: OrderedDict[str, str] = OrderedDict()

# Protect numbers + clinical units/terms so machine translation never alters dosages.
_PROTECTED_PATTERN = re.compile(
    r"(\[(?:Ref:[^\]]+|[A-Za-z][A-Za-z\s\-]+)\])"
    r"|(\b(?:eGFR|GFR|CrCl|AUC|HbA1c|INR|BP|FDA|WHO)\b)"
    r"|(\b\d+(?:[.,]\d+)?\s*(?:/\s*\d+(?:[.,]\d+)?)?\s*(?:mL/min(?:/1\.73\s*m2)?|mg/kg|mg/mL|mg/ml|mcg/kg|mg|ml|mL|mcg|gm|g|kg|IU|units?|%|hours?|hrs?|minutes?|mins?|days?|weeks?|months?|years?|times\s+daily)\b)",
    flags=re.IGNORECASE,
)


def _text_hash(text: str) -> str:
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def _has_arabic(text: str) -> bool:
    return bool(re.search(r"[\u0600-\u06FF]", text or ""))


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
                return row[0] if row else None
    except Exception:
        return None


def _db_cache_set(db_conn_fn: Callable | None, key: str, source_text: str, translated: str) -> None:
    if db_conn_fn is None:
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
    except Exception:
        pass


def _protect_terms(text: str) -> tuple[str, dict[str, str]]:
    tokens: dict[str, str] = {}

    def _repl(match: re.Match) -> str:
        placeholder = f"__MEDTOK_{len(tokens)}__"
        tokens[placeholder] = match.group(0)
        return placeholder

    protected = _PROTECTED_PATTERN.sub(_repl, text)
    return protected, tokens


def _restore_terms(text: str, tokens: dict[str, str]) -> str:
    restored = text
    for placeholder, original in tokens.items():
        restored = restored.replace(placeholder, original)
        # Handle translators inserting spaces or lowercasing tokens.
        relaxed = re.escape(placeholder).replace("_", r"\s*_?\s*")
        restored = re.sub(relaxed, original, restored, flags=re.IGNORECASE)
    return restored


def _split_chunks(text: str, max_len: int = MAX_CHUNK_CHARS) -> list[str]:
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
    return chunks


def _translate_raw_google(text: str) -> str:
    from deep_translator import GoogleTranslator

    translator = GoogleTranslator(source="en", target="ar")
    parts = _split_chunks(text)
    translated_parts: list[str] = []
    for part in parts:
        stripped = part.strip()
        if not stripped:
            translated_parts.append(part)
            continue
        out = translator.translate(stripped)
        translated_parts.append(out if out else stripped)
    return " ".join(p for p in translated_parts if p).strip()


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
    if cached is not None:
        return cached

    db_cached = _db_cache_get(db_conn_fn, key)
    if db_cached is not None:
        _lru_set(key, db_cached)
        return db_cached

    try:
        protected, tokens = _protect_terms(cleaned)
        translated = _translate_raw_google(protected)
        restored = _restore_terms(translated, tokens).strip()
        if not restored:
            return cleaned
        _lru_set(key, restored)
        _db_cache_set(db_conn_fn, key, cleaned, restored)
        return restored
    except Exception as exc:
        logger.warning("Arabic translation failed; falling back to English: %s", exc)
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
