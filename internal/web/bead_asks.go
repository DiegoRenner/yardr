package web

import (
	"context"
	"errors"

	"yardr.dev/yardr/internal/store"
)

// loadBeadPageAsks puts the asks the request's user may answer, the sign-in
// codes and held identity messages they may read, on the bead page.
func (s *Server) loadBeadPageAsks(ctx context.Context, page *BeadPage, bead, actor string) error {
	asks, err := s.openBeadAsks(ctx, bead)
	if err != nil {
		return err
	}
	page.Asks = asks
	if len(asks) > 0 {
		site, err := s.cardSite(ctx)
		if err != nil {
			return err
		}
		site.Operator = s.isOperator(ctx)
		page.site = site
	}
	for _, ask := range asks {
		if !ask.ShowsCode {
			continue
		}
		// A code the yard no longer holds is the card's refusal line, not
		// the page's failure.
		if shown, err := s.st.LoginCode(ctx, bead, ask.Ask, actor); err == nil {
			if page.LoginCodes == nil {
				page.LoginCodes = map[uint64]string{}
			}
			page.LoginCodes[ask.Ask] = shown.Code
		}
	}
	for _, ask := range asks {
		if ask.Identity == nil {
			continue
		}
		payloads, err := s.st.IdentityHeldPayloads(ctx, bead, ask.Ask, actor)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if len(payloads) > 0 {
			page.HeldPayloads = map[uint64][]string{ask.Ask: payloads}
		}
		break
	}
	return nil
}
