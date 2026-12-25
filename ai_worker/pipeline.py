import cv2
import re
import time
import sqlite3
import json
from datetime import datetime
from ultralytics import YOLO
from rapidocr_onnxruntime import RapidOCR
from rapidfuzz import process, fuzz

# استخدام نسخ ONNX الخفيفة للعمل بأقصى سرعة على المعالج (CPU)
MODEL_PATH = "best.onnx" if __import__("os").path.exists("best.onnx") else "best.pt"
DB_PATH = "medicines_pro.db"

print(f"جاري تحميل محرك ONNX ({MODEL_PATH})...")
t_init = time.time()

yolo_model = YOLO(MODEL_PATH, task="detect")
ocr_engine = RapidOCR(
    use_cls=False,
    det_limit_side_len=640,
    intra_op_num_threads=4,
    rec_batch_num=6
)
def load_medicine_index():
    conn = sqlite3.connect(DB_PATH)
    cursor = conn.cursor()
    cursor.execute("SELECT id, search_key FROM medicines")
    rows = cursor.fetchall()
    conn.close()
    keys = [r[1] for r in rows]
    ids = [r[0] for r in rows]
    return keys, ids

MED_KEYS, MED_IDS = load_medicine_index()
print(f"جاهز للعمل في {round(time.time() - t_init, 2)} ثانية ({len(MED_KEYS)} دواء).\n")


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
    
    # تصغير الصورة المقصوصة للـ OCR لو عرضها أكبر من 640px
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
        r'\b(0[1-9]|1[0-2])[/\-\.](20\d{2})\b',
        r'\b(0[1-9]|1[0-2])[/\-\.](\d{2})\b',
        r'\b(0[1-9]|[12]\d|3[01])[/\-\.](0[1-9]|1[0-2])[/\-\.](20\d{2}|\d{2})\b'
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
                    "status": "منتهي الصلاحية ⚠️" if is_expired else f"ساري الصلاحية ✅ (متبقي {days_left} يوم)"
                }
            except ValueError:
                continue

    return {"parsed_date": None, "status": "غير واضح (صوّر جانب العلبة أو ظهر الشريط)"}


def normalize_text(text: str) -> str:
    text = text.lower().strip()
    text = re.sub(r'[^a-z0-9\s]', '', text)
    return re.sub(r'\s+', ' ', text)


def get_medicine_details(ocr_candidates: list, threshold: int = 75) -> dict:
    if not ocr_candidates:
        return {"status": "not_found"}

    ignore_words = {"tablets", "capsules", "syrup", "mg", "ml", "for oral use"}
    filtered = [t for t in ocr_candidates if t.lower() not in ignore_words]

    queries = filtered[:4]
    if len(filtered) >= 2:
        queries.append(f"{filtered[0]} {filtered[1]}")

    best_med_id = None
    best_score = 0
    matched_text = ""

    for q in queries:
        clean_q = normalize_text(q)
        if len(clean_q) < 3:
            continue
        match = process.extractOne(clean_q, MED_KEYS, scorer=fuzz.WRatio)
        if match and match[1] > best_score:
            best_score = match[1]
            best_med_id = MED_IDS[match[2]]
            matched_text = q
            if best_score == 100.0:
                break

    if not best_med_id or best_score < threshold:
        return {"status": "not_found", "ocr_detected": ocr_candidates, "best_score": round(best_score, 2)}

    conn = sqlite3.connect(DB_PATH)
    conn.row_factory = sqlite3.Row
    cursor = conn.cursor()

    cursor.execute("SELECT * FROM medicines WHERE id = ?", (best_med_id,))
    med_info = dict(cursor.fetchone())

    cursor.execute("""
        SELECT ai.id, ai.name, mi.strength
        FROM active_ingredients ai
        JOIN medicine_ingredients mi ON ai.id = mi.ingredient_id
        WHERE mi.medicine_id = ?
    """, (best_med_id,))
    ing_rows = cursor.fetchall()
    ingredients = [{"name": r["name"], "strength": r["strength"]} for r in ing_rows]
    ing_ids = [r["id"] for r in ing_rows]

    cursor.execute("""
        SELECT age_category, age_description, instruction, max_daily_dose
        FROM dosages WHERE medicine_id = ?
    """, (best_med_id,))
    dosages = [dict(r) for r in cursor.fetchall()]

    alternatives = []
    if ing_ids:
        placeholders = ",".join("?" * len(ing_ids))
        cursor.execute(f"""
            SELECT DISTINCT m.brand_name, m.dosage_form
            FROM medicines m
            JOIN medicine_ingredients mi ON m.id = mi.medicine_id
            WHERE mi.ingredient_id IN ({placeholders}) AND m.id != ?
            LIMIT 5
        """, (*ing_ids, best_med_id))
        alternatives = [dict(r) for r in cursor.fetchall()]

    conn.close()

    return {
        "status": "matched",
        "matched_from": matched_text,
        "confidence": round(best_score, 2),
        "brand_name": med_info["brand_name"],
        "dosage_form": med_info["dosage_form"],
        "active_ingredients": ingredients,
        "dosages_by_age": dosages,
        "alternatives": alternatives,
        "warnings": med_info["warnings"]
    }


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
        t_yolo += (time.time() - t1)

        class_names = yolo_model.names
        box_crops, expiry_crops = [], []

        for box in results.boxes:
            cls_name = class_names[int(box.cls[0])]
            x1, y1, x2, y2 = map(int, box.xyxy[0])
            crop = img[max(0, y1):y2, max(0, x1):x2]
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
        t_ocr += (time.time() - t2)

    t3 = time.time()
    expiry_result = parse_expiry_date(all_expiry_texts)
    medicine_result = get_medicine_details(all_box_texts)
    t_db = time.time() - t3

    return {
        "timing_breakdown_sec": {
            "yolo_detection": round(t_yolo, 3),
            "ocr_reading": round(t_ocr, 3),
            "db_matching": round(t_db, 3),
            "total": round(time.time() - t_start, 3)
        },
        "expiry": expiry_result,
        "medicine": medicine_result
    }


if __name__ == "__main__":
    # تجربة أولى + تجربة ثانية لقياس السرعة الفعلية بعد التسخين
    print("--- التجربة الأولى ---")
    res1 = scan_medicine_turbo(["test_med.jpeg"])
    print(json.dumps(res1["timing_breakdown_sec"], ensure_ascii=False))

    print("\n--- التجربة الثانية (السرعة الفعلية في السيرفر) ---")
    res2 = scan_medicine_turbo(["test_med.jpeg"])
    print(json.dumps(res2, ensure_ascii=False, indent=2))