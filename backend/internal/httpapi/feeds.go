package httpapi

import (
	"net/http"
	"strconv"

	"readio/backend/internal/app"
)

type sourceRequest struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

type feedRequest struct {
	Title           string          `json:"title"`
	Description     string          `json:"description"`
	IntervalMinutes int             `json:"interval_minutes"`
	MaxItems        int             `json:"max_items"`
	ConfigVersion   int64           `json:"config_version"`
	Sources         []sourceRequest `json:"sources"`
}

func (s *Server) handleListFeeds(w http.ResponseWriter, r *http.Request) {
	limit, ok := s.parseLimit(w, r)
	if !ok {
		return
	}
	cursor, err := decodeFeedCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid_request", "Invalid cursor", nil)
		return
	}
	feeds, more, err := s.app.Store.ListFeeds(r.Context(), limit, cursor)
	if err != nil {
		s.mapStoreError(w, err)
		return
	}
	response := listResponse[feedSummaryDTO]{Items: []feedSummaryDTO{}}
	for _, summary := range feeds {
		outputURL, err := s.app.OutputURL(summary.Feed)
		if err != nil {
			s.logger.Printf("list feeds: output URL: %v", err)
			s.writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error", nil)
			return
		}
		response.Items = append(response.Items, summaryToDTO(summary, outputURL))
	}
	if more && len(feeds) > 0 {
		last := feeds[len(feeds)-1]
		encoded := encodeCursor(feedCursorPayload{CreatedAt: last.CreatedAt, ID: last.ID})
		response.NextCursor = &encoded
	}
	s.writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleCreateFeed(w http.ResponseWriter, r *http.Request) {
	var request feedRequest
	if !s.decodeJSON(w, r, &request) {
		return
	}
	details, err := s.app.CreateFeed(r.Context(), appInput(request))
	if err != nil {
		s.mapStoreError(w, err)
		return
	}
	outputURL, err := s.app.OutputURL(details.Feed)
	if err != nil {
		s.logger.Printf("create feed: output URL: %v", err)
		s.writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error", nil)
		return
	}
	w.Header().Set("Location", "/api/feeds/"+details.ID)
	s.writeJSON(w, http.StatusCreated, feedToDTO(details, outputURL))
}

func (s *Server) handleGetFeed(w http.ResponseWriter, r *http.Request) {
	details, err := s.app.Store.GetFeed(r.Context(), r.PathValue("id"))
	if err != nil {
		s.mapStoreError(w, err)
		return
	}
	outputURL, err := s.app.OutputURL(details.Feed)
	if err != nil {
		s.logger.Printf("get feed: output URL: %v", err)
		s.writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error", nil)
		return
	}
	s.writeJSON(w, http.StatusOK, feedToDTO(details, outputURL))
}

func (s *Server) handleUpdateFeed(w http.ResponseWriter, r *http.Request) {
	var request feedRequest
	if !s.decodeJSON(w, r, &request) {
		return
	}
	if request.ConfigVersion < 1 {
		s.writeError(w, http.StatusUnprocessableEntity, "validation_error", "Invalid input",
			map[string]string{"config_version": "required"})
		return
	}
	details, err := s.app.UpdateFeed(r.Context(), r.PathValue("id"), request.ConfigVersion, appInput(request))
	if err != nil {
		s.mapStoreError(w, err)
		return
	}
	outputURL, err := s.app.OutputURL(details.Feed)
	if err != nil {
		s.logger.Printf("update feed: output URL: %v", err)
		s.writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error", nil)
		return
	}
	s.writeJSON(w, http.StatusOK, feedToDTO(details, outputURL))
}

func (s *Server) handleDeleteFeed(w http.ResponseWriter, r *http.Request) {
	if err := s.app.Store.DeleteFeed(r.Context(), r.PathValue("id")); err != nil {
		s.mapStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRefreshFeed(w http.ResponseWriter, r *http.Request) {
	job, err := s.app.Refresh(r.Context(), r.PathValue("id"))
	if err != nil {
		s.mapStoreError(w, err)
		return
	}
	s.writeJSON(w, http.StatusAccepted, map[string]string{"job_id": job.ID, "status": job.Status})
}

func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request) {
	job, err := s.app.GetJob(r.Context(), r.PathValue("id"))
	if err != nil {
		s.mapStoreError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, jobToDTO(job))
}

func (s *Server) handleFeedItems(w http.ResponseWriter, r *http.Request) {
	limit, ok := s.parseLimit(w, r)
	if !ok {
		return
	}
	cursor, err := decodeItemCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid_request", "Invalid cursor", nil)
		return
	}
	feedID := r.PathValue("id")
	var generation int64
	position := 0
	if cursor != nil {
		generation = cursor.Generation
		position = cursor.Position
	} else {
		current, ready, err := s.app.Store.SnapshotGeneration(r.Context(), feedID)
		if err != nil {
			s.mapStoreError(w, err)
			return
		}
		if !ready {
			s.writeJSON(w, http.StatusOK, itemsResponse{Items: []itemDTO{}, SnapshotReady: false})
			return
		}
		generation = current
	}
	if _, err := s.app.Store.GetFeed(r.Context(), feedID); err != nil {
		s.mapStoreError(w, err)
		return
	}
	page, err := s.app.Store.SnapshotItems(r.Context(), feedID, generation, position, limit)
	if err != nil {
		s.mapStoreError(w, err)
		return
	}
	response := itemsResponse{Items: []itemDTO{}, SnapshotReady: true, Generation: page.Generation}
	for _, item := range page.Items {
		response.Items = append(response.Items, itemToDTO(item))
	}
	if page.HasMore {
		encoded := encodeCursor(itemCursorPayload{Generation: page.Generation, Position: page.NextCursor})
		response.NextCursor = &encoded
	}
	s.writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleResetToken(w http.ResponseWriter, r *http.Request) {
	outputURL, err := s.app.ResetToken(r.Context(), r.PathValue("id"))
	if err != nil {
		s.mapStoreError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"output_url": outputURL})
}

func (s *Server) parseLimit(w http.ResponseWriter, r *http.Request) (int, bool) {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return 20, true
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 || value > 100 {
		s.writeError(w, http.StatusUnprocessableEntity, "validation_error", "Invalid input",
			map[string]string{"limit": "out_of_range"})
		return 0, false
	}
	return value, true
}

func appInput(request feedRequest) app.FeedInput {
	sources := make([]app.SourceInput, 0, len(request.Sources))
	for _, source := range request.Sources {
		sources = append(sources, app.SourceInput{ID: source.ID, URL: source.URL})
	}
	return app.FeedInput{
		Title: request.Title, Description: request.Description,
		IntervalMinutes: request.IntervalMinutes, MaxItems: request.MaxItems, Sources: sources,
	}
}
