package collections

// SetAfterListHook memasang hook test yang dipanggil setelah _collections dibaca.
func SetAfterListHook(s *Service, fn func()) { s.cache.afterList = fn }
