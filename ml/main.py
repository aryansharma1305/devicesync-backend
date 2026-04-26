from fastapi import FastAPI, HTTPException
from pydantic import BaseModel

from model import predict, retrain

app = FastAPI()


class PredictRequest(BaseModel):
    vendor_id: str
    device_id: str
    os_version: str
    driver_version: str = ""


class PredictResponse(BaseModel):
    vendor_id: str
    device_id: str
    os_version: str
    avg_score: float
    risk_level: str
    predicted: bool


@app.get("/health")
def health():
    return {"status": "ok"}


@app.post("/predict", response_model=PredictResponse)
def predict_endpoint(req: PredictRequest):
    result = predict(req.vendor_id, req.device_id, req.os_version, req.driver_version)
    return {
        "vendor_id": req.vendor_id,
        "device_id": req.device_id,
        "os_version": req.os_version,
        **result,
    }


@app.post("/retrain")
def retrain_endpoint():
    try:
        result = retrain()
        return {"status": "ok", "trained_on": result["trained_on"]}
    except ValueError as err:
        raise HTTPException(status_code=422, detail=str(err)) from err
