package oauthflow

import "context"

// AuthorizeCandidate authenticates a fresh registration in isolation. Checkpoints
// belong to this attempt. The caller publishes the returned grant and consumer
// together only after revalidating ownership and the reviewed configuration.
func (s *Service) AuthorizeCandidate(ctx context.Context, initial Record, grant func(context.Context, Record, func(Record) (Record, error)) (Record, error)) (Record, error) {
	if initial.State != "pending" || initial.Version != 1 || initial.Revision != 1 || initial.ID == "" || initial.UserID == "" || initial.Tokens != (Tokens{}) || initial.PendingRegistration != nil || initial.AuthorizationAttempt != "" {
		return Record{}, ErrResource
	}
	staged := candidateStore{record: initial}
	if _, err := s.AuthorizeUsingCheckpoint(ctx, &staged, initial.ID, grant); err != nil {
		return Record{}, err
	}
	if err := ctx.Err(); err != nil {
		return Record{}, err
	}
	result := staged.record
	// Revision numbers of checkpoints were never published in the vault.
	result.Revision = 1
	return result, nil
}

// The synchronous authorization call owns this store exclusively.
type candidateStore struct {
	record Record
}

func (s *candidateStore) Load(ctx context.Context, id string) (Record, error) {
	if err := ctx.Err(); err != nil {
		return Record{}, err
	}
	if id != s.record.ID {
		return Record{}, ErrConflict
	}
	return s.record, nil
}

func (*candidateStore) Create(context.Context, Record) error { return ErrConflict }

func (s *candidateStore) CompareAndSwap(ctx context.Context, next Record, revision uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if next.ID != s.record.ID || revision != s.record.Revision || next.Revision != revision+1 {
		return ErrConflict
	}
	s.record = next
	return nil
}
