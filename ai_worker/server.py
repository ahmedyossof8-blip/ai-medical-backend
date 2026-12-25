import logging
import os
import shutil
import sys
import tempfile
import threading
from pathlib import Path
from typing import List, Optional

from fastapi import FastAPI, File, HTTPException, UploadFile, status
from starlette.concurrency import run_in_threadpool

logging.basicConfig(
    level=os.getenv("LOG_LEVEL", "INFO").upper(),
    format="%(asctime)s [%(levelname)s] %(name)s: %(message)s",
)
logger = logging.getLogger("ai_worker")

MAX_FILE_SIZE_BYTES = 10 * 1024 * 1024  # 10 MB
ALLOWED_EXTENSIONS = {".jpg", ".jpeg", ".png", ".webp", ".bmp"}
ALLOWED_CONTENT_TYPES = {
    "image/jpeg",
    "image/jpg",
    "image/png",
    "image/webp",
    "image/bmp",
    "application/octet-stream",
}


def _resolve_pipeline_dir() -> Path:
    """Locate the directory containing pipeline.py and model/DB assets."""
    env_dir = os.getenv("AI_PIPELINE_DIR", "").strip()
    candidates = []
    if env_dir:
        candidates.append(Path(env_dir).expanduser().resolve())

    server_dir = Path(__file__).resolve().parent
    candidates.extend(
        [
            Path.cwd().resolve(),
            server_dir,
            server_dir.parent,
            server_dir.parent.parent,
        ]
    )

    for candidate in candidates:
        if (candidate / "pipeline.py").is_file():
            return candidate

    raise RuntimeError(
        "Could not locate pipeline.py. Set AI_PIPELINE_DIR to the directory containing pipeline.py, best.onnx, and medicines_pro.db."
    )


def _load_pipeline():
    """Import pipeline.py with working directory set so relative model/DB paths resolve."""
    pipeline_dir = _resolve_pipeline_dir()
    if str(pipeline_dir) not in sys.path:
        sys.path.insert(0, str(pipeline_dir))

    original_cwd = Path.cwd()
    try:
        os.chdir(pipeline_dir)
        import pipeline  # type: ignore
    finally:
        os.chdir(original_cwd)

    db_override = os.getenv("DB_PATH", "").strip()
    if db_override:
        pipeline.DB_PATH = str(Path(db_override).expanduser().resolve())
    else:
        pipeline.DB_PATH = str((pipeline_dir / pipeline.DB_PATH).resolve())

    model_file = Path(getattr(pipeline, "MODEL_PATH", "best.onnx"))
    if not model_file.is_absolute():
        abs_model_path = str((pipeline_dir / model_file).resolve())
        pipeline.MODEL_PATH = abs_model_path
        pipeline.yolo_model = pipeline.YOLO(abs_model_path, task="detect")

    database_url = os.getenv("DATABASE_URL", "").strip()
    if database_url:
        logger.info(
            "Loaded AI pipeline from %s (DB: Supabase PostgreSQL, indexed medicines: %d)",
            pipeline_dir,
            len(getattr(pipeline, "MED_KEYS", [])),
        )
    else:
        logger.info(
            "Loaded AI pipeline from %s (DB: %s, indexed medicines: %d)",
            pipeline_dir,
            pipeline.DB_PATH,
            len(getattr(pipeline, "MED_KEYS", [])),
        )
    return pipeline


pipeline = _load_pipeline()
_inference_lock = threading.Lock()

app = FastAPI(
    title="Medical AI Inference Worker",
    description="Lightweight FastAPI wrapper around scan_medicine_turbo for medicine box & expiry detection.",
    version="1.0.0",
)


def _validate_and_save_upload(upload: UploadFile, target_dir: Path, prefix: str) -> Path:
    """Validate uploaded image size/type and write it to a temporary file."""
    content_type = (upload.content_type or "").lower().split(";")[0].strip()
    if content_type and content_type not in ALLOWED_CONTENT_TYPES:
        raise HTTPException(
            status_code=status.HTTP_400_BAD_REQUEST,
            detail=f"Unsupported content type '{content_type}' for {prefix}. Allowed: JPEG, PNG, WEBP.",
        )

    ext = Path(upload.filename or "").suffix.lower()
    if ext not in ALLOWED_EXTENSIONS:
        ext = ".jpg"

    temp_path = target_dir / f"{prefix}{ext}"
    total_bytes = 0
    try:
        upload.file.seek(0)
        with temp_path.open("wb") as out_file:
            while True:
                chunk = upload.file.read(64 * 1024)
                if not chunk:
                    break
                total_bytes += len(chunk)
                if total_bytes > MAX_FILE_SIZE_BYTES:
                    raise HTTPException(
                        status_code=status.HTTP_413_REQUEST_ENTITY_TOO_LARGE,
                        detail=f"{prefix} exceeds maximum allowed size of 10MB.",
                    )
                out_file.write(chunk)
    except HTTPException:
        raise
    except Exception as exc:
        logger.exception("Failed saving uploaded file %s", prefix)
        raise HTTPException(
            status_code=status.HTTP_500_INTERNAL_SERVER_ERROR,
            detail=f"Failed to process uploaded file {prefix}.",
        ) from exc

    if total_bytes == 0:
        raise HTTPException(
            status_code=status.HTTP_400_BAD_REQUEST,
            detail=f"{prefix} is empty.",
        )

    return temp_path


def _run_inference(image_paths: List[str]) -> dict:
    """Execute scan_medicine_turbo safely under an inference lock."""
    with _inference_lock:
        return pipeline.scan_medicine_turbo(image_paths)


@app.get("/internal/health")
async def health_check():
    """Return worker readiness and loaded medicine index status."""
    return {
        "status": "ok",
        "service": "ai-worker",
        "model_path": getattr(pipeline, "MODEL_PATH", "unknown"),
        "indexed_medicines": len(getattr(pipeline, "MED_KEYS", [])),
    }


@app.post("/internal/predict")
async def predict_medicine(
    front_image: UploadFile = File(..., description="Primary front image of the medicine box/strip"),
    side_image: Optional[UploadFile] = File(None, description="Optional side/back image for expiry date"),
):
    """Accept 1 or 2 medicine images, run YOLO+OCR+Fuzzy matching, and clean up temp files."""
    temp_dir = Path(tempfile.mkdtemp(prefix="med_scan_"))
    try:
        image_paths: List[str] = []
        front_path = _validate_and_save_upload(front_image, temp_dir, "front")
        image_paths.append(str(front_path))

        if side_image is not None and (side_image.filename or side_image.size):
            side_path = _validate_and_save_upload(side_image, temp_dir, "side")
            image_paths.append(str(side_path))

        result = await run_in_threadpool(_run_inference, image_paths)
        return result
    except HTTPException:
        raise
    except Exception as exc:
        logger.exception("Inference failed")
        raise HTTPException(
            status_code=status.HTTP_500_INTERNAL_SERVER_ERROR,
            detail="Medicine inference failed.",
        ) from exc
    finally:
        shutil.rmtree(temp_dir, ignore_errors=True)
        await front_image.close()
        if side_image is not None:
            await side_image.close()


if __name__ == "__main__":
    import uvicorn

    port = int(os.getenv("PORT", os.getenv("AI_WORKER_PORT", "7860")))
    uvicorn.run("server:app", host="0.0.0.0", port=port, reload=False)

