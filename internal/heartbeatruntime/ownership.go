package heartbeatruntime

import "context"

// Runtime serialization never holds Store.mu across conversation calls.
func (s *Service) own(ctx context.Context) (func(), error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.Lifetime.Done():
		return nil, s.Lifetime.Err()
	case s.ownership <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-s.ownership
			return nil, err
		}
		if err := s.Lifetime.Err(); err != nil {
			<-s.ownership
			return nil, err
		}
		return func() { <-s.ownership }, nil
	}
}
