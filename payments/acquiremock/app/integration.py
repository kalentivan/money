"""Ticketing extension of AcquireMock (invoice idempotency, lookup and full refund).

The original card checkout and OTP flow are retained. The gateway owns its DB.
Amounts follow this deployment's legacy contract: integer RUB, no fractional RUB.
"""
import asyncio
import hmac
import logging
import os
import uuid
from datetime import datetime, timedelta
from fastapi import APIRouter, Depends, Header, HTTPException
from pydantic import BaseModel, Field
from sqlalchemy import text
from sqlmodel import select
from sqlalchemy.ext.asyncio import AsyncSession
from app.database.core.session import get_db, AsyncSessionLocal
from app.models.main_models import Payment
from app.core.config import CURRENCY_CODE

logger = logging.getLogger(__name__)
router = APIRouter(prefix="/integration", tags=["ticketing"])


def authorize(authorization: str = Header(default="")):
    token = os.environ.get("GATEWAY_API_TOKEN", "")
    if not token or not hmac.compare_digest(authorization, "Bearer " + token):
        raise HTTPException(403, "invalid gateway API token")


class InvoiceInput(BaseModel):
    reference: uuid.UUID
    amount: int = Field(gt=0, le=9007199254740991)
    currency: str
    webhook_url: str
    redirect_url: str


class RefundInput(BaseModel):
    amount: int = Field(gt=0, le=9007199254740991)
    currency: str


def view(payment):
    return {"id": payment.id, "reference": payment.reference,
            "amount": int(payment.amount), "currency": CURRENCY_CODE,
            "status": payment.status,
            "refund_id": str(uuid.uuid5(uuid.NAMESPACE_URL, payment.id + ":refund")) if payment.status == "refunded" else ""}


@router.post("/invoices", dependencies=[Depends(authorize)])
async def invoice(body: InvoiceInput, db: AsyncSession = Depends(get_db)):
    if body.currency != CURRENCY_CODE:
        raise HTTPException(409, "currency mismatch")
    # Do not let an API caller turn the mock into an arbitrary webhook/redirect proxy.
    if body.webhook_url != os.environ["TICKETING_WEBHOOK_URL"] or not body.redirect_url.startswith(os.environ["TICKETING_APP_URL"].rstrip("/") + "/?booking_id="):
        raise HTTPException(400, "unregistered callback URL")
    reference = str(body.reference)
    await db.execute(text("SELECT pg_advisory_xact_lock(hashtextextended(:reference, 1729))"), {"reference": reference})
    existing = (await db.execute(select(Payment).where(Payment.reference == reference).order_by(Payment.created_at).with_for_update())).scalars().all()
    if len(existing) > 1:
        raise HTTPException(409, "ambiguous legacy payment reference; reconcile before retry")
    if existing:
        payment = existing[0]
        if int(payment.amount) != body.amount or payment.webhook_url != body.webhook_url:
            raise HTTPException(409, "invoice idempotency conflict")
    else:
        payment = Payment(id=str(uuid.uuid5(uuid.NAMESPACE_URL, "money:" + reference)), amount=body.amount,
                          reference=reference, webhook_url=body.webhook_url, redirect_url=body.redirect_url,
                          status="pending", expires_at=datetime.utcnow() + timedelta(minutes=15))
        db.add(payment)
    await db.commit()
    return view(payment)


@router.get("/payments/{payment_id}", dependencies=[Depends(authorize)])
async def lookup(payment_id: uuid.UUID, db: AsyncSession = Depends(get_db)):
    payment = await db.get(Payment, str(payment_id))
    if payment is None:
        raise HTTPException(404, "payment not found")
    return view(payment)


@router.post("/payments/{payment_id}/refund", dependencies=[Depends(authorize)])
async def refund(payment_id: uuid.UUID, body: RefundInput, db: AsyncSession = Depends(get_db)):
    payment = (await db.execute(select(Payment).where(Payment.id == str(payment_id)).with_for_update())).scalars().first()
    if payment is None:
        raise HTTPException(404, "payment not found")
    if body.amount != payment.amount or body.currency != CURRENCY_CODE:
        raise HTTPException(409, "refund amount/currency mismatch")
    if payment.status not in ("paid", "refunded"):
        raise HTTPException(409, "payment is not refundable")
    if payment.status != "refunded":
        payment.status = "refunded"
        payment.webhook_status = "pending"
        payment.webhook_attempts = 0
        payment.webhook_last_attempt = None
        payment.updated_at = datetime.utcnow()
        db.add(payment)
    # State is durable before responding; retries return the same refund ID.
    await db.commit()
    return view(payment)


async def recover_webhooks():
    from app.services.webhook_service import send_webhook_with_retry
    while True:
        try:
            async with AsyncSessionLocal() as db:
                rows = (await db.execute(select(Payment).where(
                    Payment.status.in_(["paid", "refunded"]),
                    (Payment.webhook_status.is_(None)) | (Payment.webhook_status != "success")
                ).order_by(Payment.updated_at).limit(100))).scalars().all()
                for payment in rows:
                    # No attempt ceiling: persisted charges survive a long backend outage.
                    if payment.webhook_last_attempt and (datetime.utcnow() - payment.webhook_last_attempt).total_seconds() < min(60, 2 ** min(payment.webhook_attempts, 6)):
                        continue
                    await send_webhook_with_retry(payment, db)
        except asyncio.CancelledError:
            raise
        except Exception:
            logger.exception("webhook recovery failed")
        await asyncio.sleep(5)
