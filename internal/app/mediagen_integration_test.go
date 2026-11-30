package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"audio-ui/internal/domain/entity"
	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/handler"
	"audio-ui/internal/infra/ffmpeg"
	"audio-ui/internal/infra/mediagen/seedance"
	"audio-ui/internal/infra/paths"
	"audio-ui/internal/infra/persistence"
	"audio-ui/internal/infra/secrets"
	"audio-ui/internal/service/mediagen"

	"go.uber.org/zap"
)

type integrationRoundTripper struct {
	mu          sync.Mutex
	mp4Bytes    []byte
	submitCalls []map[string]any
	pollResults map[string][]string
	pollCounts  map[string]int
	nextID      int
}

func (rt *integrationRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()

	if r.Host == "cdn.mock.local" {
		return &http.Response{
			StatusCode:    http.StatusOK,
			ContentLength: int64(len(rt.mp4Bytes)),
			Body:          io.NopCloser(bytes.NewReader(rt.mp4Bytes)),
			Header:        make(http.Header),
		}, nil
	}

	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/contents/generations/tasks") {
		raw, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(raw, &decoded)
		rt.submitCalls = append(rt.submitCalls, decoded)
		rt.nextID++
		id := "cgt-int-" + string(rune('0'+rt.nextID))
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"id":"` + id + `"}`)),
			Header:     make(http.Header),
		}, nil
	}

	if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/contents/generations/tasks/") {
		parts := strings.Split(r.URL.Path, "/")
		id := parts[len(parts)-1]
		idx := rt.pollCounts[id]
		rt.pollCounts[id] = idx + 1
		script := rt.pollResults[id]
		status := "succeeded"
		if len(script) > 0 {
			if idx >= len(script) {
				status = script[len(script)-1]
			} else {
				status = script[idx]
			}
		}
		var body string
		if status == "succeeded" {
			body = `{"id":"` + id + `","status":"succeeded","content":{"video_url":"https://cdn.mock.local/` + id + `.mp4"}}`
		} else {
			body = `{"id":"` + id + `","status":"` + status + `"}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	}

	return &http.Response{
		StatusCode: http.StatusNotFound,
		Body:       io.NopCloser(strings.NewReader(`{"error":{"code":"NOT_FOUND","message":"unknown route"}}`)),
		Header:     make(http.Header),
	}, nil
}

func TestMediaGenRealFFmpegDPAPIAndRecoveryEndToEnd(t *testing.T) {
	ctx := context.Background()
	tc, err := ffmpeg.NewLocator("").Locate()
	if err != nil {
		t.Skipf("ffmpeg unavailable for integration test: %v", err)
	}

	root := t.TempDir()
	layout, err := paths.NewResolverWith(
		func() (string, error) { return filepath.Join(root, "audio-ui.exe"), nil },
		func(string) string { return "" },
	).Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.Ensure(layout); err != nil {
		t.Fatal(err)
	}

	// Generate a real 1.0s H.264+AAC MP4 sample using local FFmpeg.
	sampleMP4 := filepath.Join(root, "sample.mp4")
	genCmd := exec.CommandContext(
		ctx,
		tc.FFmpegPath,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=duration=1.0:size=320x180:rate=10",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=1.0",
		"-c:v", "libx264", "-pix_fmt", "yuv420p",
		"-c:a", "aac",
		sampleMP4,
	)
	mp4Out, genErr := genCmd.CombinedOutput()
	if genErr != nil {
		t.Fatalf("generate sample mp4: %v (%s)", genErr, strings.TrimSpace(string(mp4Out)))
	}
	mp4Bytes, err := os.ReadFile(sampleMP4)
	if err != nil {
		t.Fatal(err)
	}

	rt := &integrationRoundTripper{
		mp4Bytes:    mp4Bytes,
		pollResults: make(map[string][]string),
		pollCounts:  make(map[string]int),
	}
	httpClient := &http.Client{Transport: rt, Timeout: 10 * time.Second}

	logger := zap.NewNop()
	bus := newWailsEventBus()
	coordinator := newWorkspaceCoordinator(bus)
	projSetup := newProjectSetup(layout, logger, coordinator.ProjectChanged)
	wfSetup := newWorkflowSetup(layout, projSetup.service, coordinator.WorkflowChanged)

	secretStore := secrets.NewDPAPISecretStore(layout.SecretsFile)
	inspector := ffmpeg.NewInspector(layout.FFmpegDir, layout.DataDir)
	provider := seedance.NewProvider(seedance.Options{
		BaseURL:    "https://ark.mock.local/api/v3",
		HTTPClient: httpClient,
		Secrets:    secretStore,
	})
	downloader := seedance.NewDownloader(seedance.DownloaderOptions{
		HTTPClient: httpClient,
	})

	newService := func() *mediagen.Service {
		return mediagen.New(mediagen.Options{
			Layout:         layout,
			Workflow:       wfSetup.service,
			Projects:       projSetup.service,
			Artifacts:      persistence.NewArtifactStoreProvider(layout),
			MediaArtifacts: persistence.NewMediaArtifactStoreProvider(layout),
			TaskStores:     persistence.NewMediaTaskStoreProvider(layout),
			Secrets:        secretStore,
			Providers:      map[string]port.VideoProvider{valueobject.ProviderSeedance: provider},
			Downloader:     downloader,
			Inspector:      inspector,
			Publisher:      bus,
			PollInterval:   10 * time.Millisecond,
		})
	}

	mgSvc := newService()
	mgHandler := handler.NewMediaGenService(mgSvc)

	// 1. Set DPAPI credential and verify plaintext key is never stored on disk.
	const rawSecret = "ark-integration-secret-key-8899"
	credStatus, err := mgHandler.SetProviderAPIKey(handler.SetProviderAPIKeyRequest{
		Provider: valueobject.ProviderSeedance,
		APIKey:   rawSecret,
	})
	if err != nil || !credStatus.Configured || credStatus.MaskedHint != "****8899" {
		t.Fatalf("SetProviderAPIKey = %+v, err=%v", credStatus, err)
	}
	secretsDisk, err := os.ReadFile(layout.SecretsFile)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(secretsDisk, []byte(rawSecret)) {
		t.Fatalf("secrets.dpapi leaked plaintext key")
	}

	// 2. Create project + prompt -> video_gen and generate v1 with real FFmpeg probing & thumbnails.
	proj, err := projSetup.service.New(ctx, "Seedance 集成闭环")
	if err != nil {
		t.Fatal(err)
	}
	pReceipt, err := wfSetup.handler.AddNode(handler.AddNodeRequest{
		ProjectID: proj.ID,
		Type:      string(valueobject.NodeTypePrompt),
		Title:     "第一镜提示词",
		Position:  entity.Position{X: 100, Y: 100},
		Params:    entity.NodeParams{Instruction: "雨夜街角霓虹倒影"},
	})
	if err != nil {
		t.Fatal(err)
	}
	v1Receipt, err := wfSetup.handler.AddNode(handler.AddNodeRequest{
		ProjectID: proj.ID,
		Type:      string(valueobject.NodeTypeVideoGen),
		Title:     "第一镜",
		Parent:    pReceipt.NodeID,
		Position:  entity.Position{X: 400, Y: 100},
	})
	if err != nil {
		t.Fatal(err)
	}

	t1, err := mgHandler.StartVideoGen(handler.StartVideoGenRequest{
		ProjectID: proj.ID,
		NodeID:    v1Receipt.NodeID,
	})
	if err != nil {
		t.Fatalf("StartVideoGen v1 error = %v", err)
	}
	done1 := waitIntegrationTask(t, mgHandler, proj.ID, t1.ID)
	if done1.Status != valueobject.MediaTaskSucceeded || done1.AssetVersion != 1 {
		t.Fatalf("done1 = %+v", done1)
	}

	// Verify real ffprobe stream info and thumbnails in video_asset@1 manifest.
	detail1, err := wfSetup.handler.GetNodeAssetVersion(v1Receipt.NodeID, 1, proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	var vidManifest valueobject.VideoAssetManifest
	if err := json.Unmarshal([]byte(detail1.Payload), &vidManifest); err != nil {
		t.Fatal(err)
	}
	if vidManifest.Stream.Video == nil || vidManifest.Stream.Video.Width != 320 || vidManifest.Stream.Video.Height != 180 {
		t.Fatalf("unexpected real ffprobe stream in manifest: %+v", vidManifest.Stream)
	}
	if vidManifest.FirstFrameThumbArtifactID == "" || vidManifest.LastFrameThumbArtifactID == "" {
		t.Fatalf("expected non-empty first/last frame thumbnails in manifest: %+v", vidManifest)
	}

	// 3. Extract real tail frame and chain into second video_gen node (first_frame, adaptive).
	chainRes, err := mgHandler.ChainTailFrameToVideoGen(handler.ChainTailFrameRequest{
		ProjectID:          proj.ID,
		VideoNodeID:        v1Receipt.NodeID,
		SourceVideoVersion: 1,
		ExtractMode:        valueobject.FrameExtractLast,
		Format:             valueobject.FrameFormatPNG,
		CreateNextVideoGen: true,
		NextVideoTitle:     "第二镜",
		NextVideoParams:    entity.NodeParams{Instruction: "人物撑伞走向镜头"},
	})
	if err != nil || chainRes.NextVideoNode == nil {
		t.Fatalf("ChainTailFrameToVideoGen error = %v", err)
	}
	imgDetail, err := wfSetup.handler.GetNodeAssetVersion(chainRes.ImageNode.ID, 1, proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	var imgManifest valueobject.ImageAssetManifest
	if err := json.Unmarshal([]byte(imgDetail.Payload), &imgManifest); err != nil {
		t.Fatal(err)
	}
	if imgManifest.Width != 320 || imgManifest.Height != 180 || imgManifest.SourceNodeID != v1Receipt.NodeID {
		t.Fatalf("unexpected extracted image manifest: %+v", imgManifest)
	}

	// 4. Re-roll first video_gen -> v2, verify pinned edge stays v1 and downstream video_gen does not auto-run.
	t2, err := mgHandler.StartVideoGen(handler.StartVideoGenRequest{
		ProjectID: proj.ID,
		NodeID:    v1Receipt.NodeID,
	})
	if err != nil {
		t.Fatal(err)
	}
	done2 := waitIntegrationTask(t, mgHandler, proj.ID, t2.ID)
	if done2.Status != valueobject.MediaTaskSucceeded || done2.AssetVersion != 2 {
		t.Fatalf("done2 = %+v", done2)
	}
	afterProj, err := projSetup.service.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range afterProj.Edges {
		if e.SourceNodeID == v1Receipt.NodeID && e.TargetNodeID == chainRes.ImageNode.ID && e.SourceVersion != 1 {
			t.Fatalf("existing edge mutated to v%d", e.SourceVersion)
		}
	}
	tasksAfterReroll, err := mgHandler.ListMediaTasks(proj.ID)
	if err != nil || len(tasksAfterReroll) != 2 {
		t.Fatalf("expected only 2 tasks (no auto cascade on downstream video_gen), got %d err=%v", len(tasksAfterReroll), err)
	}

	// 5. Second video_gen rejects non-adaptive ratio, then succeeds with Base64 first_frame + simulated restart recovery.
	if _, err := wfSetup.handler.UpdateNodeParams(chainRes.NextVideoNode.ID, "第二镜", entity.NodeParams{
		Instruction: "人物撑伞走向镜头",
		VideoGen:    &entity.VideoGenParams{AspectRatio: valueobject.VideoRatio16x9},
	}, proj.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := mgHandler.StartVideoGen(handler.StartVideoGenRequest{
		ProjectID: proj.ID,
		NodeID:    chainRes.NextVideoNode.ID,
	}); !errors.Is(err, valueobject.ErrVideoParamIncompatible) {
		t.Fatalf("expected VIDEO_PARAM_INCOMPATIBLE, got %v", err)
	}

	if _, err := wfSetup.handler.UpdateNodeParams(chainRes.NextVideoNode.ID, "第二镜", entity.NodeParams{
		Instruction: "人物撑伞走向镜头",
		VideoGen:    &entity.VideoGenParams{AspectRatio: valueobject.VideoRatioAdaptive},
	}, proj.ID); err != nil {
		t.Fatal(err)
	}

	rt.mu.Lock()
	rt.pollResults["cgt-int-3"] = []string{"running"}
	rt.mu.Unlock()

	t3, err := mgHandler.StartVideoGen(handler.StartVideoGenRequest{
		ProjectID: proj.ID,
		NodeID:    chainRes.NextVideoNode.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur, _ := mgHandler.GetMediaTask(t3.ID, proj.ID)
		if cur.Status == valueobject.MediaTaskRunning {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Simulate app restart before completion.
	mgSvc.Close()

	rt.mu.Lock()
	rt.pollResults["cgt-int-3"] = []string{"succeeded"}
	rt.pollCounts["cgt-int-3"] = 0
	lastSubmit := rt.submitCalls[len(rt.submitCalls)-1]
	rt.mu.Unlock()

	// Verify submitted JSON carried first_frame image data URL.
	items, _ := lastSubmit["content"].([]any)
	if len(items) != 2 {
		t.Fatalf("expected text + first_frame content items, got %+v", lastSubmit["content"])
	}

	mgSvcRecovered := newService()
	defer mgSvcRecovered.Close()
	if err := mgSvcRecovered.RecoverTasks(ctx); err != nil {
		t.Fatalf("RecoverTasks error = %v", err)
	}
	mgHandlerRecovered := handler.NewMediaGenService(mgSvcRecovered)
	done3 := waitIntegrationTask(t, mgHandlerRecovered, proj.ID, t3.ID)
	if done3.Status != valueobject.MediaTaskSucceeded || done3.AssetVersion != 1 {
		t.Fatalf("recovered task3 = %+v", done3)
	}

	// Verify project.json on disk contains zero secrets.
	projFile, err := os.ReadFile(filepath.Join(layout.ProjectsDir, proj.ID, "project.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(projFile, []byte(rawSecret)) {
		t.Fatalf("project.json contains secret")
	}
}

func waitIntegrationTask(t *testing.T, h *handler.MediaGenService, projectID, taskID string) entity.MediaTask {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		task, err := h.GetMediaTask(taskID, projectID)
		if err == nil && task.Status.IsTerminal() {
			return task
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("integration task %s timed out", taskID)
	return entity.MediaTask{}
}
