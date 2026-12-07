package workers

import (
	"context"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/integration"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"
	"log"
	"time"
)

type Recovery struct {
	Expiry   ports.ExpiryRepository
	Repo     ports.PaymentRecovery
	Payments *integration.Payments
}

func (w *Recovery) Run(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			call, cancel := context.WithTimeout(ctx, 60*time.Second)
			if e := w.Expiry.Expire(call, time.Now(), 100); e != nil {
				log.Printf("expire bookings: %v", e)
			}
			payments, e := w.Repo.RecoveryPayments(call)
			if e != nil {
				log.Printf("list recovery payments: %v", e)
			} else {
				for _, p := range payments {
					if call.Err() != nil {
						break
					}
					if e = w.Payments.Reconcile(call, p); e != nil {
						log.Printf("reconcile payment=%s: %v", p.ID, e)
					}
				}
			}
			cancel()
		}
	}
}
