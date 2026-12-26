import json
import os
import re
import sqlite3
import time
from datetime import datetime

import cv2
from rapidfuzz import fuzz, process
from rapidocr_onnxruntime import RapidOCR
from ultralytics import YOLO

try:
    from translator import (
        TRANSLATION_NOTE_AR,
        translate_dosages_to_arabic,
        translate_to_arabic,
    )
except ImportError:
    TRANSLATION_NOTE_AR = "ترجمة آلية استرشادية — تأكد من النشرة الأصلية أو الصيدلي قبل الاستخدام."

    def translate_to_arabic(text, db_conn_fn=None):
        return text or ""

    def translate_dosages_to_arabic(dosages, db_conn_fn=None):
        return []

MODEL_PATH = "best.onnx" if os.path.exists("best.onnx") else "best.pt"
DB_PATH = "medicines_pro.db"

EG_DRUG_MATCH_THRESHOLD = 86.0
LEGACY_MED_MATCH_THRESHOLD = 88.0

MEDICAL_DISCLAIMER_AR = (
    "معلومات مرجعية استرشادية فقط وليست روشتة طبية — استشر طبيبك أو الصيدلي قبل الاستخدام."
)

INGREDIENT_ALIAS_GROUPS = [
    {"paracetamol", "acetaminophen"},
    {"hyoscine butylbromide", "scopolamine butylbromide"},
    {"sodium hyaluronate", "hyaluronic acid", "hyaluronate sodium"},
    {"salbutamol", "albuterol"},
]

INGREDIENT_ALIAS_MAP: dict[str, list[str]] = {}
for _group in INGREDIENT_ALIAS_GROUPS:
    _sorted_group = sorted(_group)
    for _term in _sorted_group:
        INGREDIENT_ALIAS_MAP[_term] = _sorted_group

GENERIC_INGREDIENT_WORDS = {
    "sodium",
    "potassium",
    "calcium",
    "magnesium",
    "hydrochloride",
    "hcl",
    "acid",
    "water",
    "sulfate",
    "sulphate",
    "citrate",
    "maleate",
    "tartrate",
    "phosphate",
    "acetate",
    "succinate",
    "fumarate",
    "bromide",
    "chloride",
    "nitrate",
    "base",
    "anhydrous",
    "monohydrate",
    "dihydrate",
    "trihydrate",
    "hydrate",
    "salt",
    "sterile",
    "solution",
}

PACKAGING_STOPWORDS = {
    "sterile",
    "solution",
    "solutions",
    "sol",
    "soln",
    "drops",
    "drop",
    "eye",
    "eyes",
    "ear",
    "nasal",
    "ophthalmic",
    "otic",
    "tablet",
    "tablets",
    "tab",
    "tabs",
    "cap",
    "caps",
    "capsule",
    "capsules",
    "cream",
    "ointment",
    "oint",
    "gel",
    "lotion",
    "syrup",
    "syr",
    "suspension",
    "susp",
    "injection",
    "inj",
    "spray",
    "oral",
    "topical",
    "external",
    "internal",
    "use",
    "only",
    "for",
    "with",
    "and",
    "the",
    "ab",
    "extra",
    "forte",
    "plus",
    "max",
    "advance",
    "sr",
    "er",
    "xr",
    "mr",
    "cr",
    "ds",
    "fc",
    "fct",
    "fctabs",
    "sdu",
    "vial",
    "amp",
    "ampoule",
    "ampoules",
    "sachet",
    "sachets",
    "powder",
    "bottle",
    "pack",
    "box",
    "strip",
    "exp",
    "mfg",
    "lot",
    "bn",
    "batch",
    "na",
    "mg",
    "ml",
    "gm",
    "g",
    "mcg",
    "iu",
    "unit",
    "units",
    "pct",
    "percent",
    "water",
    "acid",
    "sodium",
    "hydrochloride",
    "hcl",
    "sulfate",
    "sulphate",
}


def _ensure_sslmode(dsn: str) -> str:
    lower = dsn.lower()
    if "localhost" in lower or "127.0.0.1" in lower or "sslmode=" in lower:
        return dsn
    sep = "&" if "?" in dsn else "?"
    return f"{dsn}{sep}sslmode=require"


def _get_database_url() -> str:
    return (os.getenv("DATABASE_URL") or "").strip()


def _connect_postgres(dsn: str):
    import psycopg

    # prepare_threshold=None keeps connections safe with Supabase PgBouncer Transaction Pooler (:6543).
    return psycopg.connect(_ensure_sslmode(dsn), prepare_threshold=None, autocommit=True)


def normalize_text(text: str) -> str:
    if not text:
        return ""
    text = text.lower().strip()
    text = re.sub(r"[^a-z0-9\s]", " ", text)
    return re.sub(r"\s+", " ", text).strip()


def parse_active_ingredients(raw_str: str | None) -> list[list[str]]:
    if not raw_str:
        return []
    parts = re.split(r"[+/,]", str(raw_str))
    ingredient_groups: list[list[str]] = []
    seen_canonical: set[str] = set()

    for part in parts:
        cleaned_part = part.strip()
        if not cleaned_part:
            continue

        # Handle parenthetical aliases like "PARACETAMOL(ACETAMINOPHEN)"
        raw_variants = re.findall(r"\(([^)]+)\)", cleaned_part)
        main_name = re.sub(r"\([^)]*\)", " ", cleaned_part)
        candidates = [main_name] + raw_variants

        expanded_variants: list[str] = []
        seen_var: set[str] = set()
        for cand in candidates:
            norm = normalize_text(cand)
            if not norm or norm in GENERIC_INGREDIENT_WORDS:
                continue
            tokens = [t for t in norm.split() if t]
            if not tokens or all(t in GENERIC_INGREDIENT_WORDS or t.isdigit() for t in tokens):
                continue
            if len(norm) < 3:
                continue
            for alias in INGREDIENT_ALIAS_MAP.get(norm, [norm]):
                if alias not in seen_var:
                    seen_var.add(alias)
                    expanded_variants.append(alias)

        if not expanded_variants:
            continue
        canonical_key = min(expanded_variants)
        if canonical_key not in seen_canonical:
            seen_canonical.add(canonical_key)
            ingredient_groups.append(expanded_variants)

    return ingredient_groups


def _fetch_openfda_reference_postgres(cur, raw_active_ingredient: str | None) -> dict:
    groups = parse_active_ingredients(raw_active_ingredient)
    empty_ref = {
        "clinical_reference_source": "none",
        "indications": "",
        "dosages": [],
        "warnings": "",
    }
    if not groups:
        return empty_ref

    all_terms = sorted({term for grp in groups for term in grp})
    cur.execute(
        """
        SELECT id, normalized_name
        FROM active_ingredients
        WHERE normalized_name = ANY(%s)
        """,
        (all_terms,),
    )
    term_to_ids: dict[str, set[int]] = {}
    for ing_id, norm_name in cur.fetchall():
        term_to_ids.setdefault(norm_name, set()).add(ing_id)

    matched_group_ids: list[set[int]] = []
    for grp in groups:
        ids = set()
        for term in grp:
            ids.update(term_to_ids.get(term, set()))
        if ids:
            matched_group_ids.append(ids)

    if not matched_group_ids:
        return empty_ref

    all_matched_ids = sorted({iid for s in matched_group_ids for iid in s})

    def _canonical_for_id(iid: int) -> str:
        for grp_idx, grp_ids in enumerate(matched_group_ids):
            if iid in grp_ids:
                return f"g{grp_idx}"
        return f"u{iid}"

    # 1. Exact combination match if every ingredient group matched in active_ingredients.
    if len(matched_group_ids) == len(groups):
        target_len = len(groups)
        cur.execute(
            """
            SELECT m.id,
                   COALESCE(m.indications, ''),
                   COALESCE(m.warnings, ''),
                   COUNT(DISTINCT mi.ingredient_id) AS ing_count
            FROM medicines m
            JOIN medicine_ingredients mi ON mi.medicine_id = m.id
            WHERE mi.ingredient_id = ANY(%s)
            GROUP BY m.id, m.indications, m.warnings
            HAVING (
                SELECT COUNT(*) FROM medicine_ingredients mi2 WHERE mi2.medicine_id = m.id
            ) = %s
            ORDER BY
                CASE WHEN COALESCE(m.indications, '') <> '' THEN 0 ELSE 1 END,
                CASE WHEN COALESCE(m.warnings, '') <> '' THEN 0 ELSE 1 END,
                m.id ASC
            LIMIT 5
            """,
            (all_matched_ids, target_len),
        )
        exact_rows = cur.fetchall()
        for med_id, indications, warnings, _ing_count in exact_rows:
            cur.execute(
                "SELECT ingredient_id FROM medicine_ingredients WHERE medicine_id = %s",
                (med_id,),
            )
            med_ing_groups = {_canonical_for_id(r[0]) for r in cur.fetchall()}
            if len(med_ing_groups) == target_len and all(k.startswith("g") for k in med_ing_groups):
                cur.execute(
                    """
                    SELECT age_category, COALESCE(age_description, ''), instruction, COALESCE(max_daily_dose, '')
                    FROM dosages
                    WHERE medicine_id = %s
                    ORDER BY id ASC
                    LIMIT 10
                    """,
                    (med_id,),
                )
                dosages = [
                    {
                        "age_category": r[0],
                        "age_description": r[1],
                        "instruction": r[2],
                        "max_daily_dose": r[3],
                    }
                    for r in cur.fetchall()
                ]
                if indications or warnings or dosages:
                    return {
                        "clinical_reference_source": "openfda_exact",
                        "indications": indications,
                        "dosages": dosages,
                        "warnings": warnings,
                    }

    # 2. Per-ingredient reference fallback (clearly labeled; never mix unrelated warnings).
    ing_indications: list[str] = []
    ing_warnings: list[str] = []
    ing_dosages: list[dict] = []
    for grp, grp_ids in zip(groups, matched_group_ids):
        ing_label = grp[0].title()
        cur.execute(
            """
            SELECT m.id,
                   COALESCE(m.brand_name, ''),
                   COALESCE(m.indications, ''),
                   COALESCE(m.warnings, ''),
                   (SELECT COUNT(*) FROM medicine_ingredients mi2 WHERE mi2.medicine_id = m.id) AS total_ing_count
            FROM medicines m
            JOIN medicine_ingredients mi ON mi.medicine_id = m.id
            WHERE mi.ingredient_id = ANY(%s)
            ORDER BY
                CASE WHEN (SELECT COUNT(*) FROM medicine_ingredients mi2 WHERE mi2.medicine_id = m.id) = 1 THEN 0 ELSE 1 END,
                (SELECT COUNT(*) FROM medicine_ingredients mi2 WHERE mi2.medicine_id = m.id) ASC,
                CASE WHEN COALESCE(m.indications, '') <> '' THEN 0 ELSE 1 END,
                CASE WHEN COALESCE(m.warnings, '') <> '' THEN 0 ELSE 1 END,
                m.id ASC
            LIMIT 1
            """,
            (sorted(grp_ids),),
        )
        ref_row = cur.fetchone()
        if not ref_row:
            continue
        med_id, ref_brand, ind, warn, total_ing_count = ref_row
        snippet_label = ing_label if total_ing_count == 1 else f"Ref: {ref_brand or ing_label}"
        if ind:
            ing_indications.append(f"[{snippet_label}] {ind}")
        if warn:
            ing_warnings.append(f"[{snippet_label}] {warn}")
        cur.execute(
            """
            SELECT age_category, COALESCE(age_description, ''), instruction, COALESCE(max_daily_dose, '')
            FROM dosages
            WHERE medicine_id = %s
            ORDER BY id ASC
            LIMIT 4
            """,
            (med_id,),
        )
        for r in cur.fetchall():
            ing_dosages.append(
                {
                    "age_category": r[0],
                    "age_description": f"{snippet_label} — {r[1]}" if r[1] else snippet_label,
                    "instruction": r[2],
                    "max_daily_dose": r[3],
                }
            )

    if ing_indications or ing_warnings or ing_dosages:
        return {
            "clinical_reference_source": "openfda_ingredient",
            "indications": "\n".join(ing_indications),
            "dosages": ing_dosages,
            "warnings": "\n".join(ing_warnings),
        }

    return empty_ref


def extract_brand_stem(raw_name: str) -> str:
    norm = normalize_text(raw_name)
    if not norm:
        return ""
    kept = []
    for tok in norm.split():
        if tok.isdigit() or re.fullmatch(r"\d+(mg|ml|gm|g|mcg|iu|pct)?", tok):
            break
        if tok in PACKAGING_STOPWORDS:
            if kept:
                break
            continue
        kept.append(tok)
        if len(kept) >= 3:
            break
    return " ".join(kept)


def extract_candidate_queries(ocr_candidates: list) -> list[str]:
    meaningful_tokens: list[str] = []
    seen_tokens: set[str] = set()
    queries: list[str] = []
    seen_queries: set[str] = set()

    def _add_query(q: str) -> None:
        cleaned = q.strip()
        if not cleaned or cleaned in seen_queries:
            return
        toks = cleaned.split()
        if all(t in PACKAGING_STOPWORDS or t.isdigit() for t in toks):
            return
        alpha_len = sum(len(t) for t in toks if not t.isdigit())
        if alpha_len < 4:
            return
        seen_queries.add(cleaned)
        queries.append(cleaned)

    for raw in ocr_candidates:
        norm = normalize_text(str(raw))
        if not norm:
            continue
        filtered_line = [
            t
            for t in norm.split()
            if t not in PACKAGING_STOPWORDS
            and not t.isdigit()
            and not re.fullmatch(r"\d+(mg|ml|gm|g|mcg|iu)", t)
            and len(t) >= 3
        ]
        if not filtered_line:
            continue

        # Individual strong tokens (catches e.g. "Polyfresh" inside a longer OCR line)
        for tok in filtered_line:
            if len(tok) >= 4:
                _add_query(tok)
            if tok not in seen_tokens:
                seen_tokens.add(tok)
                meaningful_tokens.append(tok)

        # Adjacent pairs within the same line (catches multi-word brands)
        for i in range(len(filtered_line) - 1):
            _add_query(f"{filtered_line[i]} {filtered_line[i + 1]}")

        if len(filtered_line) <= 3:
            _add_query(" ".join(filtered_line))

    if len(meaningful_tokens) >= 2:
        _add_query(f"{meaningful_tokens[0]} {meaningful_tokens[1]}")

    return queries


def _load_eg_drugs_index_postgres(dsn: str):
    with _connect_postgres(dsn) as conn:
        with conn.cursor() as cur:
            cur.execute(
                """
                SELECT id, trade_name_en, active_ingredient
                FROM drugs
                WHERE trade_name_en IS NOT NULL AND trade_name_en <> ''
                ORDER BY id
                """
            )
            rows = cur.fetchall()
    stems = []
    full_names = []
    ids = []
    for row_id, trade_en, _active in rows:
        stem = extract_brand_stem(trade_en)
        full_norm = normalize_text(trade_en)
        if not stem and not full_norm:
            continue
        stems.append(stem or full_norm)
        full_names.append(full_norm)
        ids.append(row_id)
    return stems, full_names, ids


def _load_legacy_medicines_index_postgres(dsn: str):
    with _connect_postgres(dsn) as conn:
        with conn.cursor() as cur:
            cur.execute("SELECT id, search_key FROM medicines ORDER BY id")
            rows = cur.fetchall()
    keys = []
    ids = []
    for row_id, search_key in rows:
        norm = normalize_text(search_key or "")
        if not norm or norm in PACKAGING_STOPWORDS:
            continue
        keys.append(norm)
        ids.append(row_id)
    return keys, ids


def _load_medicine_index_sqlite():
    if not os.path.exists(DB_PATH):
        raise RuntimeError(
            "DATABASE_URL is not set and local SQLite file "
            f"'{DB_PATH}' was not found. Set DATABASE_URL to your Supabase PostgreSQL URI."
        )
    conn = sqlite3.connect(DB_PATH)
    try:
        cursor = conn.cursor()
        cursor.execute("SELECT id, search_key FROM medicines")
        rows = cursor.fetchall()
    finally:
        conn.close()
    keys = []
    ids = []
    for row_id, search_key in rows:
        norm = normalize_text(search_key or "")
        if not norm or norm in PACKAGING_STOPWORDS:
            continue
        keys.append(norm)
        ids.append(row_id)
    return keys, ids


def load_medicine_index():
    dsn = _get_database_url()
    if dsn:
        return _load_legacy_medicines_index_postgres(dsn)
    return _load_medicine_index_sqlite()


def load_all_indexes():
    dsn = _get_database_url()
    if dsn:
        eg_stems, eg_full, eg_ids = _load_eg_drugs_index_postgres(dsn)
        med_keys, med_ids = _load_legacy_medicines_index_postgres(dsn)
        return eg_stems, eg_full, eg_ids, med_keys, med_ids
    med_keys, med_ids = _load_medicine_index_sqlite()
    return [], [], [], med_keys, med_ids


EG_DRUG_STEMS: list[str] = []
EG_DRUG_FULL_KEYS: list[str] = []
EG_DRUG_IDS: list[int] = []
MED_KEYS: list[str] = []
MED_IDS: list[int] = []

print(f"جاري تحميل محرك ONNX ({MODEL_PATH})...")
t_init = time.time()

yolo_model = YOLO(MODEL_PATH, task="detect")
ocr_engine = RapidOCR(
    use_cls=False,
    det_limit_side_len=640,
    intra_op_num_threads=4,
    rec_batch_num=6,
)

EG_DRUG_STEMS, EG_DRUG_FULL_KEYS, EG_DRUG_IDS, MED_KEYS, MED_IDS = load_all_indexes()
_backend_label = "Supabase PostgreSQL" if _get_database_url() else f"SQLite ({DB_PATH})"
print(
    f"جاهز للعمل في {round(time.time() - t_init, 2)} ثانية "
    f"(أدوية مصرية: {len(EG_DRUG_IDS)} | medicines: {len(MED_KEYS)} - {_backend_label}).\n"
)


def enhance_for_expiry(cropped_img):
    if cropped_img is None or cropped_img.size == 0:
        return cropped_img
    gray = cv2.cvtColor(cropped_img, cv2.COLOR_BGR2GRAY)
    clahe = cv2.createCLAHE(clipLimit=2.5, tileGridSize=(8, 8))
    enhanced = clahe.apply(gray)
    if enhanced.shape[0] < 100 or enhanced.shape[1] < 200:
        enhanced = cv2.resize(enhanced, None, fx=1.8, fy=1.8, interpolation=cv2.INTER_CUBIC)
    return cv2.cvtColor(enhanced, cv2.COLOR_GRAY2BGR)


def run_fast_ocr(img_bgr, enhance: bool = False) -> list:
    if img_bgr is None or img_bgr.size == 0:
        return []

    h, w = img_bgr.shape[:2]
    if max(h, w) > 640:
        scale = 640 / max(h, w)
        img_bgr = cv2.resize(img_bgr, (int(w * scale), int(h * scale)))

    target = enhance_for_expiry(img_bgr) if enhance else img_bgr
    result, _ = ocr_engine(target, use_cls=False)
    if not result:
        return []

    extracted = []
    for item in result:
        box, text, conf = item[0], str(item[1]).strip(), float(item[2])
        if conf > 0.55 and len(text) >= 2:
            height = abs(box[2][1] - box[0][1])
            extracted.append((text, height))

    extracted.sort(key=lambda x: x[1], reverse=True)
    return [x[0] for x in extracted]


def parse_expiry_date(raw_texts: list) -> dict:
    combined = " ".join(raw_texts)
    patterns = [
        r"\b(0[1-9]|1[0-2])[/\-\.](20\d{2})\b",
        r"\b(0[1-9]|1[0-2])[/\-\.](\d{2})\b",
        r"\b(0[1-9]|[12]\d|3[01])[/\-\.](0[1-9]|1[0-2])[/\-\.](20\d{2}|\d{2})\b",
    ]

    for idx, pattern in enumerate(patterns):
        match = re.search(pattern, combined)
        if match:
            found_date_str = match.group(0)
            groups = match.groups()
            try:
                if idx == 0:
                    exp_date = datetime(int(groups[1]), int(groups[0]), 28)
                elif idx == 1:
                    exp_date = datetime(2000 + int(groups[1]), int(groups[0]), 28)
                else:
                    yr = int(groups[2]) if len(groups[2]) == 4 else 2000 + int(groups[2])
                    exp_date = datetime(yr, int(groups[1]), int(groups[0]))

                days_left = (exp_date - datetime.now()).days
                is_expired = days_left < 0
                return {
                    "parsed_date": found_date_str,
                    "is_expired": is_expired,
                    "days_remaining": max(0, days_left),
                    "status": "منتهي الصلاحية ⚠️" if is_expired else f"ساري الصلاحية ✅ (متبقي {days_left} يوم)",
                }
            except ValueError:
                continue

    return {"parsed_date": None, "status": "غير واضح (صوّر جانب العلبة أو ظهر الشريط)"}


def _match_against_index(
    queries: list[str],
    keys: list[str],
    ids: list[int],
    threshold: float,
) -> tuple[int | None, float, str]:
    if not queries or not keys:
        return None, 0.0, ""

    best_id = None
    best_score = 0.0
    matched_text = ""

    for q in queries:
        match = process.extractOne(q, keys, scorer=fuzz.ratio)
        if match:
            cand_key, score, idx = match
            # Prevent a short single token from matching a completely different long key.
            if score > best_score and cand_key not in PACKAGING_STOPWORDS:
                best_score = float(score)
                best_id = ids[idx]
                matched_text = q
                if best_score == 100.0:
                    break

    if best_id is None or best_score < threshold:
        return None, best_score, matched_text
    return best_id, best_score, matched_text


def _fetch_eg_drug_details_postgres(dsn: str, drug_id: int) -> dict | None:
    with _connect_postgres(dsn) as conn:
        with conn.cursor() as cur:
            cur.execute(
                """
                SELECT id, trade_name_en, trade_name_ar, active_ingredient,
                       manufacturer, drug_class, route, price_egp, uses_ar
                FROM drugs
                WHERE id = %s
                """,
                (drug_id,),
            )
            row = cur.fetchone()
            if not row:
                return None

            (
                _id,
                trade_name_en,
                trade_name_ar,
                active_ingredient,
                manufacturer,
                drug_class,
                route,
                price_egp,
                uses_ar,
            ) = row

            ingredients = []
            if active_ingredient:
                for part in str(active_ingredient).split("+"):
                    clean_ing = part.strip()
                    if clean_ing:
                        ingredients.append({"name": clean_ing, "strength": ""})

            eg_alternatives = []
            alternatives = []
            if active_ingredient:
                target_route = (route or "").strip().upper()
                cur.execute(
                    """
                    SELECT DISTINCT ON (trade_name_en)
                           trade_name_en, trade_name_ar, manufacturer,
                           price_egp, active_ingredient, COALESCE(drug_class, ''),
                           COALESCE(route, '')
                    FROM drugs
                    WHERE UPPER(TRIM(active_ingredient)) = UPPER(TRIM(%s))
                      AND id <> %s
                      AND trade_name_en IS NOT NULL AND trade_name_en <> ''
                    ORDER BY trade_name_en, price_egp ASC NULLS LAST
                    LIMIT 200
                    """,
                    (active_ingredient, drug_id),
                )
                alt_rows = cur.fetchall()
                alt_rows.sort(
                    key=lambda r: (
                        0 if (target_route and r[6].strip().upper() == target_route) else 1,
                        r[3] is None,
                        float(r[3]) if r[3] is not None else 0.0,
                        r[0],
                    )
                )
                for r in alt_rows[:10]:
                    alt_price = float(r[3]) if r[3] is not None else None
                    eg_alternatives.append(
                        {
                            "trade_name_en": r[0],
                            "trade_name_ar": r[1],
                            "manufacturer": r[2],
                            "price_egp": alt_price,
                            "active_ingredient": r[4],
                            "route": r[6],
                        }
                    )
                    alternatives.append({"brand_name": r[0], "dosage_form": r[6] or r[5]})

            ref = _fetch_openfda_reference_postgres(cur, active_ingredient)

    dosages = list(ref["dosages"])
    if not dosages and uses_ar:
        dosages.append(
            {
                "age_category": "General",
                "age_description": "الاستخدام",
                "instruction": uses_ar,
                "max_daily_dose": "",
            }
        )

    warnings = ref["warnings"] or ""
    if price_egp is not None and not warnings:
        warnings = f"السعر الاسترشادي في مصر: {price_egp} جنيه"
    elif manufacturer and not warnings:
        warnings = f"الشركة المصنعة: {manufacturer}"

    def _db_conn_factory():
        return _connect_postgres(dsn)

    indications_text = ref["indications"] or ""
    indications_ar = translate_to_arabic(indications_text, _db_conn_factory) if indications_text else ""
    warnings_ar = translate_to_arabic(warnings, _db_conn_factory) if warnings else ""
    dosages_ar = translate_dosages_to_arabic(dosages, _db_conn_factory) if dosages else []

    return {
        "brand_name": trade_name_en,
        "brand_name_ar": trade_name_ar,
        "dosage_form": route or drug_class or "",
        "active_ingredients": ingredients,
        "dosages_by_age": dosages,
        "dosages": dosages,
        "dosages_ar": dosages_ar,
        "indications": indications_text,
        "indications_ar": indications_ar,
        "alternatives": alternatives,
        "eg_alternatives": eg_alternatives,
        "warnings": warnings,
        "warnings_ar": warnings_ar,
        "translation_note": TRANSLATION_NOTE_AR if (indications_ar or warnings_ar or dosages_ar) else "",
        "manufacturer": manufacturer,
        "drug_class": drug_class,
        "route": route,
        "price_egp": float(price_egp) if price_egp is not None else None,
        "uses_ar": uses_ar,
        "clinical_reference_source": ref["clinical_reference_source"],
        "disclaimer": MEDICAL_DISCLAIMER_AR,
        "source": "egyptian_drugs",
    }


def _find_eg_alternatives_by_ingredients_postgres(
    cur,
    ingredients: list[dict],
    target_route: str = "",
    limit: int = 10,
) -> list[dict]:
    if not ingredients:
        return []
    terms: list[str] = []
    seen_terms: set[str] = set()
    for ing in ingredients:
        name = (ing.get("name") or "").strip()
        for grp in parse_active_ingredients(name):
            for term in grp:
                if term not in seen_terms:
                    seen_terms.add(term)
                    terms.append(term)
    if not terms:
        return []

    like_patterns = [f"%{t}%" for t in terms[:6]]
    cur.execute(
        """
        SELECT DISTINCT ON (trade_name_en)
               trade_name_en, trade_name_ar, manufacturer,
               price_egp, active_ingredient, COALESCE(route, '')
        FROM drugs
        WHERE active_ingredient IS NOT NULL AND active_ingredient <> ''
          AND trade_name_en IS NOT NULL AND trade_name_en <> ''
          AND LOWER(active_ingredient) LIKE ANY(%s)
        ORDER BY trade_name_en, price_egp ASC NULLS LAST
        LIMIT 200
        """,
        (like_patterns,),
    )
    alt_rows = cur.fetchall()
    norm_route = (target_route or "").strip().upper()
    alt_rows.sort(
        key=lambda r: (
            0 if (norm_route and norm_route in r[5].strip().upper()) else 1,
            r[3] is None,
            float(r[3]) if r[3] is not None else 0.0,
            r[0],
        )
    )
    results: list[dict] = []
    for r in alt_rows[:limit]:
        results.append(
            {
                "trade_name_en": r[0],
                "trade_name_ar": r[1],
                "manufacturer": r[2],
                "price_egp": float(r[3]) if r[3] is not None else None,
                "active_ingredient": r[4],
                "route": r[5],
            }
        )
    return results


def _fetch_medicine_details_postgres(dsn: str, best_med_id: int) -> dict | None:
    with _connect_postgres(dsn) as conn:
        with conn.cursor() as cur:
            cur.execute(
                """
                SELECT id, brand_name, COALESCE(dosage_form, ''), COALESCE(route, ''),
                       COALESCE(manufacturer, ''), COALESCE(indications, ''),
                       COALESCE(warnings, ''), COALESCE(source, 'OpenFDA')
                FROM medicines
                WHERE id = %s
                """,
                (best_med_id,),
            )
            med_row = cur.fetchone()
            if not med_row:
                return None

            (
                _mid,
                brand_name,
                dosage_form,
                route,
                manufacturer,
                indications,
                warnings,
                med_source,
            ) = med_row

            cur.execute(
                """
                SELECT ai.id, ai.name, mi.strength
                FROM active_ingredients ai
                JOIN medicine_ingredients mi ON ai.id = mi.ingredient_id
                WHERE mi.medicine_id = %s
                """,
                (best_med_id,),
            )
            ing_rows = cur.fetchall()
            ingredients = [{"name": r[1], "strength": r[2]} for r in ing_rows]
            ing_ids = [r[0] for r in ing_rows]

            cur.execute(
                """
                SELECT age_category, COALESCE(age_description, ''), instruction, COALESCE(max_daily_dose, '')
                FROM dosages
                WHERE medicine_id = %s
                ORDER BY id ASC
                """,
                (best_med_id,),
            )
            dosages = [
                {
                    "age_category": r[0],
                    "age_description": r[1],
                    "instruction": r[2],
                    "max_daily_dose": r[3],
                }
                for r in cur.fetchall()
            ]

            alternatives = []
            if ing_ids:
                cur.execute(
                    """
                    SELECT DISTINCT m.brand_name, m.dosage_form
                    FROM medicines m
                    JOIN medicine_ingredients mi ON m.id = mi.medicine_id
                    WHERE mi.ingredient_id = ANY(%s) AND m.id <> %s
                    LIMIT 5
                    """,
                    (ing_ids, best_med_id),
                )
                alternatives = [{"brand_name": r[0], "dosage_form": r[1]} for r in cur.fetchall()]

            eg_alternatives = _find_eg_alternatives_by_ingredients_postgres(cur, ingredients, route)

    def _db_conn_factory():
        return _connect_postgres(dsn)

    indications_ar = translate_to_arabic(indications, _db_conn_factory) if indications else ""
    warnings_ar = translate_to_arabic(warnings, _db_conn_factory) if warnings else ""
    dosages_ar = translate_dosages_to_arabic(dosages, _db_conn_factory) if dosages else []

    return {
        "brand_name": brand_name,
        "dosage_form": dosage_form,
        "route": route,
        "manufacturer": manufacturer,
        "indications": indications,
        "indications_ar": indications_ar,
        "warnings": warnings,
        "warnings_ar": warnings_ar,
        "active_ingredients": ingredients,
        "dosages_by_age": dosages,
        "dosages": dosages,
        "dosages_ar": dosages_ar,
        "alternatives": alternatives,
        "eg_alternatives": eg_alternatives,
        "clinical_reference_source": "openfda_exact" if (indications or warnings or dosages) else "none",
        "translation_note": TRANSLATION_NOTE_AR if (indications_ar or warnings_ar or dosages_ar) else "",
        "disclaimer": MEDICAL_DISCLAIMER_AR,
        "source": med_source or "OpenFDA",
    }


def _fetch_medicine_details_sqlite(best_med_id: int) -> dict | None:
    conn = sqlite3.connect(DB_PATH)
    conn.row_factory = sqlite3.Row
    try:
        cursor = conn.cursor()
        cursor.execute("SELECT * FROM medicines WHERE id = ?", (best_med_id,))
        row = cursor.fetchone()
        if not row:
            return None
        med_info = dict(row)

        cursor.execute(
            """
            SELECT ai.id, ai.name, mi.strength
            FROM active_ingredients ai
            JOIN medicine_ingredients mi ON ai.id = mi.ingredient_id
            WHERE mi.medicine_id = ?
            """,
            (best_med_id,),
        )
        ing_rows = cursor.fetchall()
        ingredients = [{"name": r["name"], "strength": r["strength"]} for r in ing_rows]
        ing_ids = [r["id"] for r in ing_rows]

        cursor.execute(
            """
            SELECT age_category, age_description, instruction, max_daily_dose
            FROM dosages WHERE medicine_id = ?
            """,
            (best_med_id,),
        )
        dosages = [dict(r) for r in cursor.fetchall()]

        alternatives = []
        if ing_ids:
            placeholders = ",".join("?" * len(ing_ids))
            cursor.execute(
                f"""
                SELECT DISTINCT m.brand_name, m.dosage_form
                FROM medicines m
                JOIN medicine_ingredients mi ON m.id = mi.medicine_id
                WHERE mi.ingredient_id IN ({placeholders}) AND m.id != ?
                LIMIT 5
                """,
                (*ing_ids, best_med_id),
            )
            alternatives = [dict(r) for r in cursor.fetchall()]
    finally:
        conn.close()

    indications = med_info.get("indications") or ""
    warnings = med_info.get("warnings") or ""
    indications_ar = translate_to_arabic(indications) if indications else ""
    warnings_ar = translate_to_arabic(warnings) if warnings else ""
    dosages_ar = translate_dosages_to_arabic(dosages) if dosages else []

    return {
        "brand_name": med_info["brand_name"],
        "dosage_form": med_info["dosage_form"],
        "route": med_info.get("route") or "",
        "manufacturer": med_info.get("manufacturer") or "",
        "indications": indications,
        "indications_ar": indications_ar,
        "warnings": warnings,
        "warnings_ar": warnings_ar,
        "active_ingredients": ingredients,
        "dosages_by_age": dosages,
        "dosages": dosages,
        "dosages_ar": dosages_ar,
        "alternatives": alternatives,
        "clinical_reference_source": "openfda_exact" if (indications or warnings or dosages) else "none",
        "translation_note": TRANSLATION_NOTE_AR if (indications_ar or warnings_ar or dosages_ar) else "",
        "disclaimer": MEDICAL_DISCLAIMER_AR,
        "source": med_info.get("source") or "OpenFDA",
    }


def match_ocr_to_medicine(ocr_candidates: list) -> dict:
    queries = extract_candidate_queries(ocr_candidates)
    if not queries:
        return {
            "status": "not_found",
            "reason": "unrecognized_or_generic_text",
            "ocr_detected": ocr_candidates,
            "best_score": 0.0,
        }

    # 1. Prioritize Egyptian drugs table (brand stem match first).
    eg_id, eg_score, eg_query = _match_against_index(
        queries, EG_DRUG_STEMS, EG_DRUG_IDS, EG_DRUG_MATCH_THRESHOLD
    )
    if eg_id is not None:
        return {
            "source": "egyptian_drugs",
            "id": eg_id,
            "score": round(eg_score, 2),
            "matched_from": eg_query,
        }

    # 2. Fallback to OpenFDA/legacy medicines table with stricter threshold.
    med_id, med_score, med_query = _match_against_index(
        queries, MED_KEYS, MED_IDS, LEGACY_MED_MATCH_THRESHOLD
    )
    if med_id is not None:
        return {
            "source": "medicines",
            "id": med_id,
            "score": round(med_score, 2),
            "matched_from": med_query,
        }

    return {
        "status": "not_found",
        "reason": "low_confidence",
        "ocr_detected": ocr_candidates,
        "best_score": round(max(eg_score, med_score), 2),
    }


def get_medicine_details(ocr_candidates: list, threshold: float = EG_DRUG_MATCH_THRESHOLD) -> dict:
    if not ocr_candidates:
        return {"status": "not_found", "reason": "no_text_detected"}

    match_res = match_ocr_to_medicine(ocr_candidates)
    if match_res.get("status") == "not_found":
        return match_res

    dsn = _get_database_url()
    source = match_res["source"]
    matched_id = match_res["id"]

    if source == "egyptian_drugs" and dsn:
        details = _fetch_eg_drug_details_postgres(dsn, matched_id)
    elif dsn:
        details = _fetch_medicine_details_postgres(dsn, matched_id)
    else:
        details = _fetch_medicine_details_sqlite(matched_id)

    if not details:
        return {
            "status": "not_found",
            "reason": "record_missing",
            "ocr_detected": ocr_candidates,
            "best_score": match_res["score"],
        }

    result = {
        "status": "matched",
        "source": details.get("source", source),
        "matched_from": match_res["matched_from"],
        "confidence": match_res["score"],
        "brand_name": details["brand_name"],
        "dosage_form": details["dosage_form"],
        "active_ingredients": details["active_ingredients"],
        "dosages_by_age": details["dosages_by_age"],
        "alternatives": details["alternatives"],
        "warnings": details["warnings"],
    }
    for opt_key in (
        "brand_name_ar",
        "manufacturer",
        "drug_class",
        "route",
        "price_egp",
        "uses_ar",
        "eg_alternatives",
        "clinical_reference_source",
        "indications",
        "indications_ar",
        "warnings_ar",
        "dosages",
        "dosages_ar",
        "translation_note",
        "disclaimer",
    ):
        if opt_key in details:
            result[opt_key] = details[opt_key]
    return result


def scan_medicine_turbo(image_paths: list) -> dict:
    t_start = time.time()
    all_box_texts = []
    all_expiry_texts = []

    t_yolo = 0.0
    t_ocr = 0.0

    for path in image_paths:
        img = cv2.imread(path)
        if img is None:
            continue

        h, w = img.shape[:2]
        if max(h, w) > 800:
            scale = 800 / max(h, w)
            img = cv2.resize(img, (int(w * scale), int(h * scale)))

        t1 = time.time()
        results = yolo_model.predict(source=img, conf=0.35, imgsz=640, verbose=False)[0]
        t_yolo += time.time() - t1

        class_names = yolo_model.names
        box_crops, expiry_crops = [], []

        for box in results.boxes:
            cls_name = class_names[int(box.cls[0])]
            x1, y1, x2, y2 = map(int, box.xyxy[0])
            crop = img[max(0, y1) : y2, max(0, x1) : x2]
            if cls_name == "medicine_box":
                box_crops.append(crop)
            elif cls_name == "expiry_date":
                expiry_crops.append(crop)

        t2 = time.time()
        for crop in expiry_crops:
            all_expiry_texts.extend(run_fast_ocr(crop, enhance=True))

        target = box_crops[0] if box_crops else img
        texts = run_fast_ocr(target, enhance=False)
        all_box_texts.extend(texts)
        all_expiry_texts.extend(texts)
        t_ocr += time.time() - t2

    t3 = time.time()
    expiry_result = parse_expiry_date(all_expiry_texts)
    medicine_result = get_medicine_details(all_box_texts)
    t_db = time.time() - t3

    return {
        "timing_breakdown_sec": {
            "yolo_detection": round(t_yolo, 3),
            "ocr_reading": round(t_ocr, 3),
            "db_matching": round(t_db, 3),
            "total": round(time.time() - t_start, 3),
        },
        "expiry": expiry_result,
        "medicine": medicine_result,
    }


if __name__ == "__main__":
    print("--- التجربة الأولى ---")
    res1 = scan_medicine_turbo(["test_med.jpeg"])
    print(json.dumps(res1["timing_breakdown_sec"], ensure_ascii=False))

    print("\n--- التجربة الثانية (السرعة الفعلية في السيرفر) ---")
    res2 = scan_medicine_turbo(["test_med.jpeg"])
    print(json.dumps(res2, ensure_ascii=False, indent=2))
