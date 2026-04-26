import os

import pandas as pd

from train import build_features, load_model, load_outcomes, save_model, train_model

_model = None


def get_model():
    global _model
    if _model is None:
        if os.path.exists("model.json"):
            _model = load_model("model.json")
        else:
            return None
    return _model


def predict(
    vendor_id: str,
    device_id: str,
    os_version: str,
    driver_version: str = "",
) -> dict:
    model = get_model()
    if model is None:
        return {"risk_level": "unknown", "avg_score": -1, "predicted": False}

    features = build_features(
        pd.DataFrame(
            [
                {
                    "vendor_id": vendor_id,
                    "device_id": device_id,
                    "os_version": os_version,
                    "driver_version": driver_version,
                }
            ]
        )
    )

    prob = float(model.predict_proba(features)[0][1])
    risk_level = "low" if prob >= 0.85 else "medium" if prob >= 0.50 else "high"
    return {
        "avg_score": round(prob, 4),
        "risk_level": risk_level,
        "predicted": True,
    }


def retrain() -> dict:
    outcomes = load_outcomes()
    trained_model = train_model(outcomes)
    save_model(trained_model)
    global _model
    _model = trained_model
    return {"trained_on": len(outcomes)}
