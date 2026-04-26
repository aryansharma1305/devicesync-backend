import os

import pandas as pd
import pytest
from fastapi.testclient import TestClient
from xgboost import XGBClassifier

import model as model_module
from db import get_conn
from main import app
from model import predict, retrain
from train import build_features, load_model, load_outcomes, save_model, train_model


@pytest.fixture(autouse=True)
def seeded_outcomes():
    if "DATABASE_URL" not in os.environ:
        pytest.skip("DATABASE_URL not set")

    machine_hash = "ml-test-machine"
    vendor_ids = ["046d", "8086", "10ec"]
    device_ids = ["c52b", "9d71", "8168"]
    results = [
        "success",
        "success",
        "success",
        "success",
        "success",
        "failure",
        "failure",
        "failure",
        "partial",
        "partial",
        "success",
        "failure",
        "success",
        "failure",
        "success",
    ]

    with get_conn() as conn:
        with conn.cursor() as cur:
            cur.execute(
                """
                INSERT INTO orgs (name, plan, api_key_hash)
                VALUES ('ML Test Org', 'free', 'ml-test-api-key-hash')
                RETURNING id
                """
            )
            org_id = cur.fetchone()[0]
            cur.execute(
                """
                INSERT INTO machines (machine_hash, os, os_version, org_id)
                VALUES (%s, 'darwin', '14.4.1', %s)
                RETURNING id
                """,
                (machine_hash, org_id),
            )
            machine_id = cur.fetchone()[0]

            for index, result in enumerate(results):
                cur.execute(
                    """
                    INSERT INTO outcomes
                        (machine_id, vendor_id, device_id, driver_version,
                         os_version, result, error_code, reported_at)
                    VALUES (%s, %s, %s, %s, '14.4.1', %s, NULL, NOW())
                    """,
                    (
                        machine_id,
                        vendor_ids[index % len(vendor_ids)],
                        device_ids[index % len(device_ids)],
                        f"{7 + (index % 3)}.00",
                        result,
                    ),
                )
        conn.commit()

    yield

    with get_conn() as conn:
        with conn.cursor() as cur:
            cur.execute("DELETE FROM orgs WHERE name='ML Test Org'")
        conn.commit()

    if os.path.exists("model.json"):
        os.remove("model.json")
    model_module._model = None


def test_load_outcomes_returns_dataframe():
    df = load_outcomes()
    assert list(df.columns) == [
        "vendor_id",
        "device_id",
        "os_version",
        "driver_version",
        "label",
    ]
    assert len(df) >= 15


def test_build_features_shape():
    df = pd.DataFrame(
        [
            {"vendor_id": "046d", "device_id": "c52b", "os_version": "14.4.1", "driver_version": "7.00"},
            {"vendor_id": "8086", "device_id": "9d71", "os_version": "14.4.1", "driver_version": "8.00"},
            {"vendor_id": "10ec", "device_id": "8168", "os_version": "14.4.1", "driver_version": "9.00"},
        ]
    )
    features = build_features(df)
    assert list(features.columns) == [
        "vendor_hash",
        "device_hash",
        "os_major",
        "driver_major",
    ]
    assert features.shape == (3, 4)


def test_build_features_bad_os_version():
    df = pd.DataFrame(
        [{"vendor_id": "046d", "device_id": "c52b", "os_version": "unknown", "driver_version": "7.00"}]
    )
    features = build_features(df)
    assert int(features.loc[0, "os_major"]) == 0


def test_train_model_success():
    model = train_model(load_outcomes())
    assert isinstance(model, XGBClassifier)


def test_train_model_insufficient_data():
    df = load_outcomes().head(5)
    with pytest.raises(ValueError):
        train_model(df)


def test_save_and_load_model(tmp_path):
    trained_model = train_model(load_outcomes())
    model_path = tmp_path / "test_model.json"
    save_model(trained_model, str(model_path))
    loaded_model = load_model(str(model_path))
    features = build_features(
        pd.DataFrame([{"vendor_id": "046d", "device_id": "c52b", "os_version": "14.4.1", "driver_version": "7.00"}])
    )
    proba = loaded_model.predict_proba(features)
    assert proba.shape == (1, 2)


def test_predict_with_model():
    trained_model = train_model(load_outcomes())
    save_model(trained_model)
    model_module._model = None
    result = predict("046d", "c52b", "14.4.1", "7.00")
    assert set(result.keys()) == {"avg_score", "risk_level", "predicted"}
    assert result["predicted"] is True
    assert result["risk_level"] in ("low", "medium", "high")


def test_predict_no_model():
    if os.path.exists("model.json"):
        os.remove("model.json")
    model_module._model = None
    result = predict("046d", "c52b", "14.4.1", "7.00")
    assert result["predicted"] is False
    assert result["risk_level"] == "unknown"


def test_retrain_endpoint():
    client = TestClient(app)
    response = client.post("/retrain")
    assert response.status_code == 200
    assert response.json()["trained_on"] >= 15


def test_predict_endpoint():
    retrain()
    client = TestClient(app)
    response = client.post(
        "/predict",
        json={"vendor_id": "046d", "device_id": "c52b", "os_version": "14.4.1"},
    )
    assert response.status_code == 200
    payload = response.json()
    assert payload["risk_level"] in ("low", "medium", "high")
    assert payload["predicted"] is True


def test_health_endpoint():
    client = TestClient(app)
    response = client.get("/health")
    assert response.status_code == 200
    assert response.json() == {"status": "ok"}
