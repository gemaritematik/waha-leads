package clients

// Service mendaftarkan dan mengautentikasi klien. Registrasi ada di
// register.go, autentikasi di authenticate.go.
type Service struct{ d Deps }

func New(d Deps) *Service { return &Service{d} }
