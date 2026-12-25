---
title: Ai Medical Worker
emoji: 💊
colorFrom: teal
colorTo: green
sdk: docker
app_port: 7860
pinned: false
---

# Ai Medical — Python AI Inference Worker

FastAPI microservice wrapping `scan_medicine_turbo` (`YOLOv11` ONNX + `RapidOCR` + `RapidFuzz`) on CPU, listening on port `7860`.

## Required Assets & Git LFS

Before pushing this directory to a Hugging Face Docker Space, copy `pipeline.py`, `best.onnx`, and `medicines_pro.db` into this directory and track large binary files with Git LFS:

```bash
git lfs install
git lfs track "*.onnx" "*.db"
```
