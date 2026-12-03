package jobs

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"text/template"
	"time"
	"unicode/utf8"

	"assistente/internal/pluginpackage"

	"github.com/robfig/cron/v3"
	"gopkg.in/yaml.v3"
)

// Parse decodifica YAML em um Job e valida campos obrigatorios.
func Parse(data []byte) (*Job, error) {
	return parseJob(data, false)
}

// MarshalPackageDefinition serializa a definição nativa sem metadados da conta.
func MarshalPackageDefinition(job *Job) ([]byte, error) {
	definition := *job
	definition.Metadata = Metadata{}
	definition.Enabled = false
	data, err := yaml.Marshal(&definition)
	if err != nil {
		return nil, err
	}
	if _, err := ParsePackageDefinition(data); err != nil {
		return nil, err
	}
	return data, nil
}

// PackageDefinitionDigest compara programações pela definição efetiva gravada
// no repositório. A identidade do componente e da ferramenta é conferida à parte.
func PackageDefinitionDigest(job *Job) (string, error) {
	definition := *job
	definition.ID = "job"
	definition.Tool = strings.TrimSpace(job.Tool)
	definition.Name = strings.TrimSpace(job.Name)
	definition.Description = strings.TrimSpace(job.Description)
	definition.Tags = uniqueSlugs(job.Tags)
	slices.Sort(definition.Tags)
	// A persistência identifica cada gatilho pela sua configuração normalizada.
	triggers := map[string]Trigger{}
	for _, trigger := range WithManualTrigger(job.Triggers) {
		value := normalizeTriggerForStorage(trigger)
		key, err := marshalJSON(value)
		if err != nil {
			return "", err
		}
		triggers[string(key)] = value
	}
	definition.Triggers = make([]Trigger, 0, len(triggers))
	for _, key := range slices.Sorted(maps.Keys(triggers)) {
		definition.Triggers = append(definition.Triggers, triggers[key])
	}
	raw, err := MarshalPackageDefinition(&definition)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw)), nil
}

// ParsePackageDefinition aplica o limite do pacote antes de usar o leitor nativo.
func ParsePackageDefinition(data []byte) (*Job, error) {
	if len(data) > pluginpackage.MaxFileBytes || !utf8.Valid(data) {
		return nil, fmt.Errorf("invalid packaged job size or encoding")
	}
	return parseJob(data, true)
}

func parseJob(data []byte, packaged bool) (*Job, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(packaged)
	var job Job
	if err := decoder.Decode(&job); err != nil {
		return nil, fmt.Errorf("yaml parse error: %w", err)
	}
	if packaged {
		job.Tool = strings.TrimSpace(job.Tool)
		if err := decoder.Decode(new(any)); err != io.EOF {
			return nil, fmt.Errorf("expected a single job definition")
		}
	}
	if err := Validate(&job); err != nil {
		return nil, err
	}
	return &job, nil
}

// Validate verifica regras de negocio do Job.
func Validate(job *Job) error {
	if job.MaxRunsPerHour < 0 {
		return fmt.Errorf("job validation: max_runs_per_hour must not be negative")
	}
	if job.ID == "" {
		return fmt.Errorf("job validation: 'id' is required")
	}

	if strings.ContainsAny(job.ID, " /\\") {
		return fmt.Errorf("job validation: 'id' must not contain spaces or path separators: %q", job.ID)
	}

	if job.Tool == "" {
		return fmt.Errorf("job validation [%s]: 'tool' is required", job.ID)
	}

	if len(job.Triggers) == 0 {
		return fmt.Errorf("job validation [%s]: at least one trigger is required", job.ID)
	}

	for i, t := range job.Triggers {
		if err := validateTrigger(job.ID, i, &t); err != nil {
			return err
		}
	}

	if err := validateErrorPolicy(job.ID, &job.ErrorPolicy); err != nil {
		return err
	}

	if err := validateConditions(job); err != nil {
		return err
	}

	return nil
}

func validateTrigger(jobID string, idx int, t *Trigger) error {
	prefix := fmt.Sprintf("job validation [%s] trigger[%d]", jobID, idx)

	switch t.Type {
	case TriggerCron:
		if t.Expression == "" {
			return fmt.Errorf("%s: cron trigger requires 'expression'", prefix)
		}
		// robfig/cron v3 expects a literal space between the zone and schedule.
		if strings.HasPrefix(t.Expression, "TZ=") || strings.HasPrefix(t.Expression, "CRON_TZ=") {
			zone, schedule, ok := strings.Cut(t.Expression, " ")
			if !ok || strings.HasSuffix(zone, "=") || strings.TrimSpace(schedule) == "" {
				return fmt.Errorf("%s: expected timezone followed by cron schedule", prefix)
			}
		}
		parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
		if _, err := parser.Parse(t.Expression); err != nil {
			return fmt.Errorf("%s: invalid cron expression %q: %w", prefix, t.Expression, err)
		}

	case TriggerInterval:
		if t.Every == "" {
			return fmt.Errorf("%s: interval trigger requires 'every'", prefix)
		}
		if _, err := parseInterval(t.Every); err != nil {
			return fmt.Errorf("%s: invalid interval %q: %w", prefix, t.Every, err)
		}

	case TriggerEvent:
		if t.Listen == "" {
			return fmt.Errorf("%s: event trigger requires 'listen'", prefix)
		}

	case TriggerHotkey:
		if t.Keys == "" {
			return fmt.Errorf("%s: hotkey trigger requires 'keys'", prefix)
		}

	case TriggerManual:
		// nenhuma validacao extra

	case TriggerWebhook:
		if t.Path == "" {
			return fmt.Errorf("%s: webhook trigger requires 'path'", prefix)
		}

	default:
		return fmt.Errorf("%s: unknown trigger type %q", prefix, t.Type)
	}

	return nil
}

func validateErrorPolicy(jobID string, ep *ErrorPolicy) error {
	if ep.Strategy == "" {
		return nil
	}

	switch ep.Strategy {
	case ErrorRetry, ErrorStop, ErrorSkip:
		// ok
	default:
		return fmt.Errorf("job validation [%s]: unknown error strategy %q", jobID, ep.Strategy)
	}

	if ep.Strategy == ErrorRetry && ep.MaxRetries <= 0 {
		return fmt.Errorf("job validation [%s]: retry strategy requires max_retries > 0", jobID)
	}

	if ep.Backoff != "" {
		switch ep.Backoff {
		case BackoffLinear, BackoffExponential, BackoffFixed:
			// ok
		default:
			return fmt.Errorf("job validation [%s]: unknown backoff type %q", jobID, ep.Backoff)
		}
	}

	return nil
}

func validateConditions(job *Job) error {
	funcs := templateFuncs(nil)

	for i, t := range job.Triggers {
		if t.When != "" {
			if _, err := template.New("").Funcs(funcs).Parse(t.When); err != nil {
				return fmt.Errorf("job validation [%s] trigger[%d]: invalid when template: %w", job.ID, i, err)
			}
		}
	}

	if job.Events.EmitWhen != "" {
		if _, err := template.New("").Funcs(funcs).Parse(job.Events.EmitWhen); err != nil {
			return fmt.Errorf("job validation [%s]: invalid emit_when template: %w", job.ID, err)
		}
	}

	return nil
}

// parseInterval converte strings como "2h", "30m", "1h30m" em time.Duration.
func parseInterval(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty interval")
	}

	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, err
	}

	if d <= 0 {
		return 0, fmt.Errorf("interval must be positive, got %s", d)
	}

	return d, nil
}
