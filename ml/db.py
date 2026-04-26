import os

import psycopg2
from dotenv import load_dotenv

load_dotenv(dotenv_path=os.path.join(os.path.dirname(__file__), "..", ".env"))


def get_conn():
    return psycopg2.connect(os.environ["DATABASE_URL"])
