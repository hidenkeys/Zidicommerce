package core

import "gorm.io/gorm"

// WithDB retains configured notifications and other service dependencies while
// binding mutations to the caller's transaction.
func (s *Service) WithDB(db *gorm.DB) *Service {
	copy := *s
	copy.db = db
	return &copy
}
