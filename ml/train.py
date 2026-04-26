import pandas as pd
import xgboost as xgb

from db import get_conn


def load_outcomes() -> pd.DataFrame:
    with get_conn() as conn:
        df = pd.read_sql_query(
            """
            SELECT vendor_id, device_id, os_version, driver_version, result
            FROM outcomes
            """,
            conn,
        )

    label_map = {
        "success": 1,
        "partial": 0,
        "failure": 0,
    }
    df["label"] = df["result"].map(label_map).fillna(0).astype(int)
    return df[["vendor_id", "device_id", "os_version", "driver_version", "label"]]


def build_features(df: pd.DataFrame) -> pd.DataFrame:
    return pd.DataFrame(
        {
            "vendor_hash": df["vendor_id"].apply(_hex_mod),
            "device_hash": df["device_id"].apply(_hex_mod),
            "os_major": df["os_version"].apply(_major_version),
            "driver_major": df["driver_version"].apply(_major_version),
        }
    )


def train_model(df: pd.DataFrame) -> xgb.XGBClassifier:
    if len(df) < 10:
        raise ValueError("Not enough outcome data to train (need >= 10 rows)")

    X = build_features(df)
    y = df["label"]
    model = xgb.XGBClassifier(
        n_estimators=100,
        max_depth=4,
        learning_rate=0.1,
        use_label_encoder=False,
        eval_metric="logloss",
        random_state=42,
    )
    model.fit(X, y)
    return model


def save_model(model, path: str = "model.json"):
    model.save_model(path)


def load_model(path: str = "model.json") -> xgb.XGBClassifier:
    model = xgb.XGBClassifier()
    model.load_model(path)
    return model


def _hex_mod(value: str) -> int:
    try:
        return int(str(value), 16) % 100000
    except (TypeError, ValueError):
        return 0


def _major_version(value: str) -> int:
    try:
        return int(str(value).split(".")[0])
    except (TypeError, ValueError):
        return 0


if __name__ == "__main__":
    outcomes = load_outcomes()
    trained_model = train_model(outcomes)
    save_model(trained_model)
    print(f"Model trained on {len(outcomes)} outcomes and saved to model.json")
