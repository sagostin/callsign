package esl

import (
	"callsign/models"
	"callsign/services/esl/route"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
)

// Service defines the interface for ESL service modules.
// All modules share one outbound socket listener; the dispatcher picks the
// module from the callsign_app channel variable (see package route).
type Service interface {
	// Name returns the unique name of the service. It is the value the
	// dialplan puts in callsign_app to reach this module.
	Name() string

	// Init initializes the service with access to the manager
	Init(manager *Manager) error

	// Handle processes a call. The dispatcher has already sent "connect";
	// info is the reply, carrying the channel's headers and variables.
	// Handle serves one call. Execute on the Call waits for the application
	// to finish (see Call); the module owns the call until it returns.
	Handle(call *Call, info *eventsocket.Event)

	// Shutdown gracefully shuts down the service
	Shutdown()
}

// BaseService provides common functionality for services
type BaseService struct {
	name    string
	manager *Manager
	mu      sync.RWMutex
}

// NewBaseService creates a new base service
func NewBaseService(name string) *BaseService {
	return &BaseService{name: name}
}

func (s *BaseService) Name() string { return s.name }

func (s *BaseService) Init(manager *Manager) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.manager = manager
	return nil
}

func (s *BaseService) Manager() *Manager {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.manager
}

func (s *BaseService) Shutdown() {
	// Override in subclasses if needed
}

// ModuleRegistry manages service modules and the shared outbound listener
type ModuleRegistry struct {
	services map[string]Service
	server   *Server
	manager  *Manager // set by InitAll, before calls arrive
	mu       sync.RWMutex
}

// NewModuleRegistry creates a new module registry
func NewModuleRegistry() *ModuleRegistry {
	return &ModuleRegistry{services: make(map[string]Service)}
}

// Register adds a service module to the registry
func (r *ModuleRegistry) Register(service Service) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	name := service.Name()
	if _, exists := r.services[name]; exists {
		return fmt.Errorf("service %s already registered", name)
	}

	r.services[name] = service
	log.Infof("Registered ESL module: %s", name)
	return nil
}

// InitAll initializes all registered services
func (r *ModuleRegistry) InitAll(manager *Manager) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.manager = manager
	for name, service := range r.services {
		log.Infof("Initializing ESL module: %s", name)
		if err := service.Init(manager); err != nil {
			return fmt.Errorf("failed to init %s: %w", name, err)
		}
	}
	return nil
}

// StartAll starts the single outbound listener that serves every module
func (r *ModuleRegistry) StartAll(address string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.server != nil {
		return fmt.Errorf("outbound ESL listener already started")
	}
	server := NewServer(address, r.dispatch)
	if err := server.Start(); err != nil {
		return err
	}
	r.server = server
	log.Infof("Outbound ESL listener on %s serving modules: %v", address, r.namesLocked())
	return nil
}

// dispatch sends "connect", reads callsign_app and hands the call to that module
func (r *ModuleRegistry) dispatch(conn *eventsocket.Connection) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Errorf("ESL dispatch: module panic (recovered): %v", rec)
			conn.Close()
		}
	}()

	info, err := conn.Send("connect")
	if err != nil {
		log.Errorf("ESL dispatch: connect failed: %v", err)
		conn.Close()
		return
	}

	name := info.Get("Variable_" + route.VarName)
	inferred := false
	if name == "" {
		name = route.Infer(info.Get)
		inferred = true
	}

	svc := r.Get(name)
	if svc == nil {
		log.WithFields(log.Fields{
			"uuid":   info.Get("Unique-Id"),
			"module": name,
		}).Error("ESL dispatch: no module registered for callsign_app; hanging up")
		conn.Execute("hangup", "SERVICE_UNAVAILABLE", false)
		conn.Close()
		return
	}

	if inferred {
		log.WithFields(log.Fields{
			"uuid":   info.Get("Unique-Id"),
			"module": name,
		}).Debug("ESL dispatch: callsign_app not set, module inferred from channel variables")
	}
	// Journey steps are stamped in FreeSWITCH's time, like call records.
	models.SyncSwitchClock(info.Get("Event-Date-Timestamp"))
	call := NewCall(conn, info)
	if m := r.manager; m != nil && m.DB != nil {
		tenantID, pack := callLanguage(m.DB, info)
		call.useLanguage(tenantID, pack, info.Get("Variable_sound_prefix"))
	}
	svc.Handle(call, info)
}

// StopAll shuts down every module and the shared listener
func (r *ModuleRegistry) StopAll() {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.server != nil {
		r.server.Stop(10 * time.Second)
		r.server = nil
	}
	for name, service := range r.services {
		log.Infof("Stopping ESL module: %s", name)
		service.Shutdown()
	}
}

// Get returns a service by name
func (r *ModuleRegistry) Get(name string) Service {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.services[name]
}

// List returns all registered service names
func (r *ModuleRegistry) List() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.namesLocked()
}

func (r *ModuleRegistry) namesLocked() []string {
	names := make([]string, 0, len(r.services))
	for name := range r.services {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
