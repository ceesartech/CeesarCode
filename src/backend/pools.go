package main

// Question pools: generate a set of questions once from the existing generation form, keep
// them on disk, and draw from the pool per session so the interview is not the same static
// statement every time.
//
// Pool questions replace the statement of non-executable rounds (design, review, written,
// behavioral). Executable rounds keep their fixture-backed statement, because a judge needs
// matching test cases and a generated question has none. Claiming otherwise would produce a
// round that can never be scored.

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

// PoolQuestion is one generated question. Primitive decides which rounds it may fill.
type PoolQuestion struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Statement string   `json:"statement"`
	Primitive string   `json:"primitive"`
	Rubric    []string `json:"rubric,omitempty"`
}

// PoolRequest is the subset of the generation form a pool records for provenance.
type PoolRequest struct {
	Company       string `json:"company"`
	Role          string `json:"role"`
	Level         string `json:"level"`
	InterviewType string `json:"interviewType,omitempty"`
	QuestionType  string `json:"questionType,omitempty"`
	JobSummary    string `json:"jobSummary,omitempty"`
	Count         int    `json:"count"`
}

// QuestionPool is one stored set of questions.
type QuestionPool struct {
	ID             string         `json:"id"`
	Label          string         `json:"label"`
	Kind           string         `json:"kind,omitempty"`
	Track          string         `json:"track,omitempty"`
	VerifiedDigest string         `json:"verifiedDigest,omitempty"`
	Request        PoolRequest    `json:"request"`
	Questions      []PoolQuestion `json:"questions"`
	Provider       string         `json:"provider,omitempty"`
	Model          string         `json:"model,omitempty"`
	GeneratedAt    string         `json:"generatedAt"`
}

func sanitizePoolForResponse(pool *QuestionPool) *QuestionPool {
	if pool == nil {
		return nil
	}
	copyPool := *pool
	copyPool.VerifiedDigest = ""
	if pool.Questions != nil {
		copyPool.Questions = append([]PoolQuestion(nil), pool.Questions...)
	}
	return &copyPool
}

func poolsDir() string {
	return filepath.Join(interviewRoot(), "pools")
}

func savePool(pool *QuestionPool) error {
	dir := poolsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(pool, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, pool.ID+".json.tmp")
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, pool.ID+".json"))
}

func loadPool(id string) (*QuestionPool, error) {
	path, err := safeJoin(poolsDir(), id+".json")
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var pool QuestionPool
	if err := json.Unmarshal(raw, &pool); err != nil {
		return nil, err
	}
	if err := validatePool(&pool); err != nil {
		return nil, err
	}
	return &pool, nil
}

func listPools() ([]QuestionPool, error) {
	entries, err := os.ReadDir(poolsDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var pools []QuestionPool
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(poolsDir(), entry.Name()))
		if readErr != nil {
			log.Printf("pools: cannot read %s: %v", entry.Name(), readErr)
			continue
		}
		var pool QuestionPool
		if jsonErr := json.Unmarshal(raw, &pool); jsonErr != nil {
			log.Printf("pools: cannot parse %s: %v", entry.Name(), jsonErr)
			continue
		}
		if validErr := validatePool(&pool); validErr != nil {
			log.Printf("pools: skipping invalid %s: %v", entry.Name(), validErr)
			continue
		}
		pools = append(pools, pool)
	}
	sort.Slice(pools, func(i, j int) bool { return pools[i].GeneratedAt > pools[j].GeneratedAt })
	return pools, nil
}

// buildPoolPrompt asks for a strict JSON array so the reply is machine readable. Only the
// form fields are sent: no candidate data and no fixtures.
func buildPoolPrompt(req PoolRequest) string {
	var b strings.Builder
	b.WriteString("Generate interview questions for a technical interview.\n")
	b.WriteString("Each question must be self-contained, answerable in a written response, and free of trick wording.\n\n")
	fmt.Fprintf(&b, "Company: %s\nRole: %s\nLevel: %s\n", req.Company, req.Role, req.Level)
	if req.InterviewType != "" {
		fmt.Fprintf(&b, "Interview type: %s\n", req.InterviewType)
	}
	if req.JobSummary != "" {
		fmt.Fprintf(&b, "Role summary: %s\n", req.JobSummary)
	}
	fmt.Fprintf(&b, "Number of questions: %d\n\n", req.Count)
	b.WriteString("For each question choose primitive from: design, review, written, behavioral.\n")
	b.WriteString("Use design for architecture, review for critiquing an approach or diff, ")
	b.WriteString("written for math or analysis, behavioral for experience questions.\n\n")
	b.WriteString("Reply with ONLY a JSON object, no prose and no code fences:\n")
	b.WriteString(`{"questions":[{"title":"<short title>","statement":"<2 to 5 sentences>","primitive":"<design|review|written|behavioral>"}]}`)
	return b.String()
}

// parsePoolJSON takes the outermost braces and keeps only usable questions.
func parsePoolJSON(raw string) ([]PoolQuestion, error) {
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("no JSON object in model reply")
	}
	var parsed struct {
		Questions []struct {
			Title     string `json:"title"`
			Statement string `json:"statement"`
			Primitive string `json:"primitive"`
		} `json:"questions"`
	}
	if err := json.Unmarshal([]byte(raw[start:end+1]), &parsed); err != nil {
		return nil, fmt.Errorf("model reply is not valid JSON: %w", err)
	}

	allowed := allowedPoolPrimitives
	seenStatement := make(map[string]bool, len(parsed.Questions))
	questions := make([]PoolQuestion, 0, len(parsed.Questions))
	for _, q := range parsed.Questions {
		title := strings.TrimSpace(q.Title)
		statement := strings.TrimSpace(q.Statement)
		primitive := strings.ToLower(strings.TrimSpace(q.Primitive))
		if title == "" || statement == "" {
			continue
		}
		// Models repeat themselves; the same question twice would let a session draw it twice.
		key := strings.Join(strings.Fields(strings.ToLower(statement)), " ")
		if seenStatement[key] {
			continue
		}
		seenStatement[key] = true
		if !allowed[primitive] {
			primitive = "design"
		}
		questions = append(questions, PoolQuestion{
			ID:        uuid.NewString(),
			Title:     title,
			Statement: statement,
			Primitive: primitive,
		})
	}
	if len(questions) == 0 {
		return nil, fmt.Errorf("model returned no usable questions")
	}
	return questions, nil
}

// handleInterviewPools creates a pool or lists the stored ones.
func handleInterviewPools(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		// The pool index leads to full question banks, so a candidate must not read it.
		if !requireInterviewer(w, r) {
			return
		}
		pools, err := listPools()
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		type poolView struct {
			ID          string `json:"id"`
			Label       string `json:"label"`
			Kind        string `json:"kind,omitempty"`
			Track       string `json:"track,omitempty"`
			Count       int    `json:"count"`
			GeneratedAt string `json:"generatedAt"`
			Provider    string `json:"provider,omitempty"`
			Model       string `json:"model,omitempty"`
		}
		views := make([]poolView, 0, len(pools))
		for _, p := range pools {
			views = append(views, poolView{
				ID: p.ID, Label: p.Label, Kind: p.Kind, Track: p.Track, Count: len(p.Questions),
				GeneratedAt: p.GeneratedAt, Provider: p.Provider, Model: p.Model,
			})
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"pools": views})

	case http.MethodPost:
		handleCreatePool(w, r)

	default:
		writeJSONError(w, http.StatusMethodNotAllowed, "GET or POST only")
	}
}

func handleCreatePool(w http.ResponseWriter, r *http.Request) {
	// Generating a pool spends provider credit, so it is an interviewer action.
	if !requireInterviewer(w, r) {
		return
	}
	var req struct {
		PoolRequest
		LLM *llmSetupInput `json:"llm,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad request: "+err.Error())
		return
	}
	if strings.TrimSpace(req.Company) == "" || strings.TrimSpace(req.Role) == "" || strings.TrimSpace(req.Level) == "" {
		writeJSONError(w, http.StatusBadRequest, "company, role and level are required")
		return
	}
	isPilot := strings.TrimSpace(req.QuestionType) == verifiedCodingPilotKind
	pilotTrack := verifiedCodingPilotTrack
	if isPilot {
		if strings.TrimSpace(req.InterviewType) != "" {
			pilotTrack = strings.ToLower(strings.TrimSpace(req.InterviewType))
		}
		if !isSupportedVerifiedCodingPilotTrack(pilotTrack) {
			writeJSONError(w, http.StatusBadRequest, "verified coding pilot does not support track "+pilotTrack)
			return
		}
		if !verifiedCodingPilotTrackEnabled(pilotTrack) {
			writeJSONError(w, http.StatusForbidden, "verified coding pilot is disabled")
			return
		}
		if req.Count <= 0 {
			req.Count = 1
		} else if req.Count != 1 {
			writeJSONError(w, http.StatusBadRequest, "verified coding pilot requires count 1")
			return
		}
	} else {
		if req.Count <= 0 {
			req.Count = 5
		}
		if req.Count > 20 {
			writeJSONError(w, http.StatusBadRequest, "count must be 20 or fewer")
			return
		}
	}

	var providerID, modelID, tempKey string
	if req.LLM != nil {
		provider, err := validateLLMPair(req.LLM.Provider, req.LLM.Model)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, scrubSecret(err.Error(), req.LLM.APIKey))
			return
		}
		providerID, modelID = provider.ID, req.LLM.Model
		if req.LLM.APIKey != "" {
			if !requireTemporaryKeyAccess(w, r) {
				return
			}
			if temporaryKeysDisabled() {
				writeJSONErrorWithCode(w, http.StatusForbidden, errCodeLLMCredentialUnavailable, "temporary LLM keys are disabled")
				return
			}
			if !providerSupportsTemporaryKey(provider) {
				writeJSONError(w, http.StatusBadRequest, "provider "+provider.ID+" does not support temporary API keys")
				return
			}
			if err := validateTemporaryAPIKey(req.LLM.APIKey); err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			for _, field := range []string{req.Company, req.Role, req.Level, req.InterviewType, req.QuestionType, req.JobSummary} {
				if strings.Contains(field, req.LLM.APIKey) {
					writeJSONError(w, http.StatusBadRequest, "pool metadata must not contain the API key")
					return
				}
			}
			tempKey = req.LLM.APIKey
		} else if !providerConfigured(provider) {
			writeJSONError(w, http.StatusBadRequest, "provider "+provider.ID+" has no credentials configured ("+provider.KeyEnv+")")
			return
		}
	} else {
		providerID, modelID = defaultLLMSelection()
	}

	label := fmt.Sprintf("%s %s %s", req.Company, req.Role, req.Level)
	var pool *QuestionPool
	if isPilot {
		var prompt string
		switch pilotTrack {
		case verifiedCodingPilotTrack:
			prompt = buildVerifiedCodingPrompt(req.PoolRequest)
		case verifiedCodingPilotMLETrack:
			prompt = buildVerifiedMLEPrompt(req.PoolRequest)
		case verifiedCodingPilotQuantTrack:
			prompt = buildVerifiedQuantPrompt(req.PoolRequest)
		default:
			writeJSONError(w, http.StatusBadRequest, "verified coding pilot does not support track "+pilotTrack)
			return
		}
		raw, err := llmCompleteFn(providerID, modelID, llmRequest{
			System:      "You generate strict JSON specifications for bounded coding problems.",
			Prompt:      prompt,
			Temperature: 0.2,
			MaxTokens:   maxPilotCompletionTokens,
			apiKey:      tempKey,
		})
		if err != nil {
			var httpErr *llmHTTPStatusError
			if tempKey != "" && errors.As(err, &httpErr) && httpErr.statusCode == http.StatusUnauthorized {
				writeJSONErrorWithCode(w, http.StatusConflict, errCodeLLMCredentialUnavailable, "temporary LLM credential was rejected by the provider")
				return
			}
			writeJSONError(w, http.StatusBadGateway, "verified coding pilot generation failed: "+scrubSecret(err.Error(), tempKey))
			return
		}

		var statement string
		var questionTitle string
		var questionRubric []string
		var sweBundle *VerifiedCodingBundle
		var mleBundle *VerifiedCodingMLEBundle
		var quantBundle *VerifiedCodingQuantBundle
		switch pilotTrack {
		case verifiedCodingPilotTrack:
			sweBundle, statement, err = verifyPilotProposal(raw)
			questionTitle = "Contiguous Runs Meeting Threshold"
			questionRubric = []string{"Problem decomposition", "Edge case handling", "Time and space complexity"}
		case verifiedCodingPilotMLETrack:
			mleBundle, statement, err = verifyMLEPilotProposal(raw)
			questionTitle = verifiedCodingMLEQuestionTit
			questionRubric = []string{"Problem formulation", "Edge case handling", "Time and space complexity"}
		case verifiedCodingPilotQuantTrack:
			quantBundle, statement, err = verifyQuantPilotProposal(raw)
			questionTitle = verifiedCodingQuantQuestionTit
			questionRubric = []string{"Algorithmic efficiency", "Numerical precision", "Edge case handling"}
		}
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, "verified coding pilot verification failed: "+scrubSecret(err.Error(), tempKey))
			return
		}
		interviewMu.Lock()
		var digest string
		var saveBundleErr error
		switch pilotTrack {
		case verifiedCodingPilotTrack:
			digest, saveBundleErr = saveVerifiedCodingBundle(sweBundle)
		case verifiedCodingPilotMLETrack:
			digest, saveBundleErr = saveVerifiedCodingMLEBundle(mleBundle)
		case verifiedCodingPilotQuantTrack:
			digest, saveBundleErr = saveVerifiedCodingQuantBundle(quantBundle)
		}
		if saveBundleErr != nil {
			interviewMu.Unlock()
			writeJSONError(w, http.StatusInternalServerError, "could not store the verified coding tests")
			return
		}
		pool = &QuestionPool{
			ID:             uuid.NewString(),
			Label:          label,
			Kind:           verifiedCodingPilotKind,
			Track:          pilotTrack,
			VerifiedDigest: digest,
			Request:        req.PoolRequest,
			Questions: []PoolQuestion{{
				ID:        uuid.NewString(),
				Title:     questionTitle,
				Statement: statement,
				Primitive: "code",
				Rubric:    questionRubric,
			}},
			Provider:    providerID,
			Model:       modelID,
			GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		}
		err = savePool(pool)
		interviewMu.Unlock()
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, scrubSecret(err.Error(), tempKey))
			return
		}
		writeJSON(w, http.StatusCreated, map[string]interface{}{"pool": sanitizePoolForResponse(pool)})
		return
	}

	raw, err := llmCompleteFn(providerID, modelID, llmRequest{
		System:      "You write realistic, fair technical interview questions.",
		Prompt:      buildPoolPrompt(req.PoolRequest),
		Temperature: 0.7,
		apiKey:      tempKey,
	})
	if err != nil {
		// Nothing is stored on failure, so a partial pool can never be drawn from.
		var httpErr *llmHTTPStatusError
		if tempKey != "" && errors.As(err, &httpErr) && httpErr.statusCode == http.StatusUnauthorized {
			writeJSONErrorWithCode(w, http.StatusConflict, errCodeLLMCredentialUnavailable, "temporary LLM credential was rejected by the provider")
			return
		}
		writeJSONError(w, http.StatusBadGateway, "question generation failed: "+scrubSecret(err.Error(), tempKey))
		return
	}
	questions, err := parsePoolJSON(raw)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "question generation failed: "+scrubSecret(err.Error(), tempKey))
		return
	}
	for i := range questions {
		questions[i].Title = scrubSecret(questions[i].Title, tempKey)
		questions[i].Statement = scrubSecret(questions[i].Statement, tempKey)
		questions[i].Primitive = scrubSecret(questions[i].Primitive, tempKey)
		for j := range questions[i].Rubric {
			questions[i].Rubric[j] = scrubSecret(questions[i].Rubric[j], tempKey)
		}
	}

	pool = &QuestionPool{
		ID:          uuid.NewString(),
		Label:       label,
		Request:     req.PoolRequest,
		Questions:   questions,
		Provider:    providerID,
		Model:       modelID,
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
	}

	interviewMu.Lock()
	err = savePool(pool)
	interviewMu.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, scrubSecret(err.Error(), tempKey))
		return
	}
	writeJSON(w, http.StatusCreated, map[string]interface{}{"pool": sanitizePoolForResponse(pool)})
}

// handleInterviewPoolRoutes serves one pool by id.
func handleInterviewPoolRoutes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "GET only")
		return
	}
	// A pool holds every candidate question for a role; reading it is reading the exam.
	if !requireInterviewer(w, r) {
		return
	}
	id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/interviews/pools/"), "/")
	if id == "" || strings.Contains(id, "/") {
		writeJSONError(w, http.StatusNotFound, "not found")
		return
	}
	pool, err := loadPool(id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "pool not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"pool": sanitizePoolForResponse(pool)})
}

// poolEligible reports whether a round's statement can be replaced by a generated question.
// A round judged against fixtures cannot, and neither can a round whose statement is bound to
// a fixed artifact: a review diff or debug starter code only makes sense with its own prompt.
func poolEligible(round *InterviewRound) bool {
	return round.Evaluator == "none" && round.ReviewDiff == "" && round.StarterDir == ""
}

var allowedPoolPrimitives = map[string]bool{"design": true, "review": true, "written": true, "behavioral": true}

// validatePool checks a stored pool before it is listed or drawn from, so a hand-edited or
// truncated file cannot appear as a usable pool.
func validatePool(pool *QuestionPool) error {
	if pool == nil || pool.ID == "" {
		return fmt.Errorf("pool has no id")
	}
	if len(pool.Questions) == 0 {
		return fmt.Errorf("pool %s has no questions", pool.ID)
	}
	if isVerifiedCodingPilotPool(pool) {
		if !isSupportedVerifiedCodingPilotTrack(pool.Track) {
			return fmt.Errorf("pool %s has invalid pilot track %q", pool.ID, pool.Track)
		}
		if len(pool.Questions) != 1 {
			return fmt.Errorf("pool %s pilot must have exactly 1 question", pool.ID)
		}
		if !isValidSHA256Hex(pool.VerifiedDigest) {
			return fmt.Errorf("pool %s pilot has invalid verified digest", pool.ID)
		}
		q := pool.Questions[0]
		if q.ID == "" || strings.TrimSpace(q.Title) == "" || strings.TrimSpace(q.Statement) == "" || q.Primitive != "code" {
			return fmt.Errorf("pool %s pilot question is incomplete", pool.ID)
		}
		return nil
	}
	seen := make(map[string]bool, len(pool.Questions))
	for i, q := range pool.Questions {
		if q.ID == "" || strings.TrimSpace(q.Title) == "" || strings.TrimSpace(q.Statement) == "" {
			return fmt.Errorf("pool %s question %d is incomplete", pool.ID, i)
		}
		if !allowedPoolPrimitives[q.Primitive] {
			return fmt.Errorf("pool %s question %d has unknown primitive %q", pool.ID, i, q.Primitive)
		}
		if seen[q.ID] {
			return fmt.Errorf("pool %s repeats question id %s", pool.ID, q.ID)
		}
		seen[q.ID] = true
	}
	return nil
}

// drawQuestions picks a distinct question per round where a pool question is allowed.
// Executable rounds are skipped: they are judged against fixtures, and a generated question
// has none. If the pool runs out, later rounds keep their original statement rather than
// repeating a question the candidate has already seen.
func drawQuestions(pool *QuestionPool, rounds []*InterviewRound) map[string]PoolQuestion {
	drawn := make(map[string]PoolQuestion)
	if pool == nil || len(pool.Questions) == 0 {
		return drawn
	}

	// Shuffle once so the draw is random but stable within a session.
	order := make([]int, len(pool.Questions))
	for i := range order {
		order[i] = i
	}
	rand.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })

	used := make(map[string]bool)
	// Older pools were stored before generation deduplicated statements, so check the text
	// too: the same question under two ids must not be drawn twice in one session.
	usedStatement := make(map[string]bool)
	normalise := func(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }
	// Only an unused question with the same primitive may fill a round. Falling back to any
	// primitive produced nonsense such as a behavioral question attached to a review diff.
	take := func(primitive string) (PoolQuestion, bool) {
		for _, idx := range order {
			candidate := pool.Questions[idx]
			if used[candidate.ID] || candidate.Primitive != primitive || usedStatement[normalise(candidate.Statement)] {
				continue
			}
			used[candidate.ID] = true
			usedStatement[normalise(candidate.Statement)] = true
			return candidate, true
		}
		return PoolQuestion{}, false
	}

	for _, round := range rounds {
		if !poolEligible(round) {
			continue
		}
		question, ok := take(round.Primitive)
		if !ok {
			continue
		}
		drawn[round.ID] = question
		round.Statement = question.Statement
		if len(question.Rubric) > 0 {
			round.Rubric = question.Rubric
		}
		round.DrawnQuestionID = question.ID
		round.DrawnQuestionTitle = question.Title
	}
	return drawn
}
