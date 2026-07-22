package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func checkSuite(id int64, app App, conclusion CheckSuiteConclusion) CheckSuite {
	return CheckSuite{
		Id:                  id,
		Conclusion:          conclusion,
		LatestCheckRunCount: 1,
		App:                 app,
	}
}

func workflowRun(
	id int64,
	workflowId int64,
	runNumber int,
	runAttempt int,
	checkSuiteId int64,
	event string,
) WorkflowRun {
	return WorkflowRun{
		Id:           id,
		WorkflowId:   workflowId,
		RunNumber:    runNumber,
		RunAttempt:   runAttempt,
		CheckSuiteId: checkSuiteId,
		Event:        event,
	}
}

func checkSuiteIds(checkSuites []CheckSuite) []int64 {
	ids := make([]int64, 0, len(checkSuites))
	for _, checkSuite := range checkSuites {
		ids = append(ids, checkSuite.Id)
	}
	return ids
}

func TestFilterLatestGithubActionsCheckSuites(t *testing.T) {
	githubActions := App{Id: 15368, Name: GithubActionsAppName, Slug: "github-actions"}
	azurePipelines := App{Id: 9426, Name: AzurePipelinesAppName, Slug: "azure-pipelines"}

	tests := []struct {
		name                string
		checkSuites         []CheckSuite
		workflowRuns        []WorkflowRun
		expectedIds         []int64
		expectedConclusions map[int64]CheckSuiteConclusion
	}{
		{
			name: "ignores stale failure after newer workflow success",
			checkSuites: []CheckSuite{
				checkSuite(1, githubActions, CheckSuiteConclusionFailure),
				checkSuite(2, githubActions, CheckSuiteConclusionSuccess),
				checkSuite(3, azurePipelines, CheckSuiteConclusionSuccess),
			},
			workflowRuns: []WorkflowRun{
				workflowRun(101, 10, 20, 1, 1, "pull_request"),
				workflowRun(102, 10, 21, 1, 2, "pull_request"),
			},
			expectedIds: []int64{2, 3},
		},
		{
			name: "retains latest workflow failure",
			checkSuites: []CheckSuite{
				checkSuite(1, githubActions, CheckSuiteConclusionSuccess),
				checkSuite(2, githubActions, CheckSuiteConclusionFailure),
			},
			workflowRuns: []WorkflowRun{
				workflowRun(101, 10, 20, 1, 1, "pull_request"),
				workflowRun(102, 10, 21, 1, 2, "pull_request"),
			},
			expectedIds: []int64{2},
		},
		{
			name: "retains latest rerun attempt",
			checkSuites: []CheckSuite{
				checkSuite(1, githubActions, CheckSuiteConclusionFailure),
				checkSuite(2, githubActions, CheckSuiteConclusionSuccess),
			},
			workflowRuns: []WorkflowRun{
				workflowRun(101, 10, 20, 1, 1, "pull_request"),
				workflowRun(102, 10, 20, 2, 2, "pull_request"),
			},
			expectedIds: []int64{2},
		},
		{
			name: "retains separate workflow events",
			checkSuites: []CheckSuite{
				checkSuite(1, githubActions, CheckSuiteConclusionSuccess),
				checkSuite(2, githubActions, CheckSuiteConclusionSuccess),
			},
			workflowRuns: []WorkflowRun{
				workflowRun(101, 10, 20, 1, 1, "pull_request"),
				workflowRun(102, 10, 21, 1, 2, "workflow_dispatch"),
			},
			expectedIds: []int64{1, 2},
		},
		{
			name: "retains separate workflows",
			checkSuites: []CheckSuite{
				checkSuite(1, githubActions, CheckSuiteConclusionSuccess),
				checkSuite(2, githubActions, CheckSuiteConclusionSuccess),
			},
			workflowRuns: []WorkflowRun{
				workflowRun(101, 10, 20, 1, 1, "pull_request"),
				workflowRun(102, 11, 20, 1, 2, "pull_request"),
			},
			expectedIds: []int64{1, 2},
		},
		{
			name: "retains suite without workflow metadata",
			checkSuites: []CheckSuite{
				checkSuite(1, githubActions, CheckSuiteConclusionFailure),
				checkSuite(2, githubActions, CheckSuiteConclusionSuccess),
			},
			workflowRuns: []WorkflowRun{
				workflowRun(102, 10, 21, 1, 2, "pull_request"),
			},
			expectedIds: []int64{1, 2},
		},
		{
			name: "treats unavailable latest suite as pending",
			checkSuites: []CheckSuite{
				checkSuite(1, githubActions, CheckSuiteConclusionSuccess),
			},
			workflowRuns: []WorkflowRun{
				workflowRun(101, 10, 20, 1, 1, "pull_request"),
				workflowRun(102, 10, 21, 1, 99, "pull_request"),
			},
			expectedIds:         []int64{99},
			expectedConclusions: map[int64]CheckSuiteConclusion{99: CheckSuiteConclusionEmpty},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actual := filterLatestGithubActionsCheckSuites(test.checkSuites, test.workflowRuns)
			if !reflect.DeepEqual(test.expectedIds, checkSuiteIds(actual)) {
				t.Fatalf("expected suite IDs %v, got %v", test.expectedIds, checkSuiteIds(actual))
			}
			for _, checkSuite := range actual {
				expectedConclusion, ok := test.expectedConclusions[checkSuite.Id]
				if ok && checkSuite.Conclusion != expectedConclusion {
					t.Fatalf(
						"expected suite %d conclusion %q, got %q",
						checkSuite.Id,
						expectedConclusion,
						checkSuite.Conclusion)
				}
			}
		})
	}
}

func TestGetCheckSuiteStatusesPaginatesAndIgnoresSupersededWorkflowRuns(t *testing.T) {
	githubActions := App{Id: 15368, Name: GithubActionsAppName, Slug: "github-actions"}
	azurePipelines := App{Id: 9426, Name: AzurePipelinesAppName, Slug: "azure-pipelines"}

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/check-suites") && req.URL.Query().Get("page") == "":
			if req.URL.Query().Get("per_page") != "100" {
				t.Errorf("expected check suites per_page=100, got %q", req.URL.Query().Get("per_page"))
			}
			w.Header().Set("Link", fmt.Sprintf(`<%s%s?page=2&per_page=100>; rel="next"`, server.URL, req.URL.Path))
			writeJson(t, w, CheckSuites{
				Count: 3,
				CheckSuites: []CheckSuite{
					checkSuite(1, githubActions, CheckSuiteConclusionFailure),
					checkSuite(3, azurePipelines, CheckSuiteConclusionSuccess),
				},
			})
		case strings.HasSuffix(req.URL.Path, "/check-suites") && req.URL.Query().Get("page") == "2":
			writeJson(t, w, CheckSuites{
				Count: 3,
				CheckSuites: []CheckSuite{
					checkSuite(2, githubActions, CheckSuiteConclusionSuccess),
				},
			})
		case strings.HasSuffix(req.URL.Path, "/actions/runs") && req.URL.Query().Get("page") == "":
			if req.URL.Query().Get("head_sha") != "abc123" {
				t.Errorf("expected workflow run head_sha=abc123, got %q", req.URL.Query().Get("head_sha"))
			}
			w.Header().Set(
				"Link",
				fmt.Sprintf(
					`<%s%s?head_sha=abc123&page=2&per_page=100>; rel="next"`,
					server.URL,
					req.URL.Path))
			writeJson(t, w, WorkflowRuns{
				Count: 2,
				WorkflowRuns: []WorkflowRun{
					workflowRun(101, 10, 20, 1, 1, "pull_request"),
				},
			})
		case strings.HasSuffix(req.URL.Path, "/actions/runs") && req.URL.Query().Get("page") == "2":
			writeJson(t, w, WorkflowRuns{
				Count: 2,
				WorkflowRuns: []WorkflowRun{
					workflowRun(102, 10, 21, 1, 2, "pull_request"),
				},
			})
		default:
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL.String())
		}
	}))
	defer server.Close()

	client, err := NewGithubClient(server.URL, "", GithubActionsAppSlug, AzurePipelinesAppSlug)
	if err != nil {
		t.Fatal(err)
	}

	checkSuites, err := client.GetCheckSuiteStatuses(
		"https://api.github.com/repos/Azure/azure-dev/commits/abc123/check-suites")
	if err != nil {
		t.Fatal(err)
	}

	expectedIds := []int64{3, 2}
	if !reflect.DeepEqual(expectedIds, checkSuiteIds(checkSuites)) {
		t.Fatalf("expected suite IDs %v, got %v", expectedIds, checkSuiteIds(checkSuites))
	}
}

func TestGetCheckSuiteStatusesFallsBackWhenActionsPermissionIsMissing(t *testing.T) {
	githubActions := App{Id: 15368, Name: GithubActionsAppName, Slug: "github-actions"}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/check-suites"):
			writeJson(t, w, CheckSuites{
				Count: 2,
				CheckSuites: []CheckSuite{
					checkSuite(1, githubActions, CheckSuiteConclusionFailure),
					checkSuite(2, githubActions, CheckSuiteConclusionSuccess),
				},
			})
		case strings.HasSuffix(req.URL.Path, "/actions/runs"):
			http.Error(w, `{"message":"Resource not accessible by integration"}`, http.StatusForbidden)
		default:
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL.String())
		}
	}))
	defer server.Close()

	client, err := NewGithubClient(server.URL, "", GithubActionsAppSlug)
	if err != nil {
		t.Fatal(err)
	}

	checkSuites, err := client.GetCheckSuiteStatuses(
		"https://api.github.com/repos/Azure/azure-dev/commits/abc123/check-suites")
	if err != nil {
		t.Fatal(err)
	}

	expectedIds := []int64{1, 2}
	if !reflect.DeepEqual(expectedIds, checkSuiteIds(checkSuites)) {
		t.Fatalf("expected suite IDs %v, got %v", expectedIds, checkSuiteIds(checkSuites))
	}
}

func TestGetCheckSuiteStatusesTreatsLatestZeroRunWorkflowAsPending(t *testing.T) {
	githubActions := App{Id: 15368, Name: GithubActionsAppName, Slug: GithubActionsAppSlug}
	azurePipelines := App{Id: 9426, Name: AzurePipelinesAppName, Slug: AzurePipelinesAppSlug}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/check-suites"):
			zeroRunSuite := checkSuite(2, githubActions, CheckSuiteConclusionEmpty)
			zeroRunSuite.LatestCheckRunCount = 0
			writeJson(t, w, CheckSuites{
				Count: 2,
				CheckSuites: []CheckSuite{
					checkSuite(1, azurePipelines, CheckSuiteConclusionSuccess),
					zeroRunSuite,
				},
			})
		case strings.HasSuffix(req.URL.Path, "/actions/runs"):
			writeJson(t, w, WorkflowRuns{
				Count: 1,
				WorkflowRuns: []WorkflowRun{
					workflowRun(101, 10, 20, 1, 2, "pull_request"),
				},
			})
		default:
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL.String())
		}
	}))
	defer server.Close()

	client, err := NewGithubClient(server.URL, "", GithubActionsAppSlug, AzurePipelinesAppSlug)
	if err != nil {
		t.Fatal(err)
	}

	checkSuites, err := client.GetCheckSuiteStatuses(
		"https://api.github.com/repos/Azure/azure-dev/commits/abc123/check-suites")
	if err != nil {
		t.Fatal(err)
	}

	expectedIds := []int64{1, 2}
	if !reflect.DeepEqual(expectedIds, checkSuiteIds(checkSuites)) {
		t.Fatalf("expected suite IDs %v, got %v", expectedIds, checkSuiteIds(checkSuites))
	}
	if checkSuites[1].Conclusion != CheckSuiteConclusionEmpty {
		t.Fatalf("expected zero-run workflow to remain pending, got %q", checkSuites[1].Conclusion)
	}
}

func TestGetCheckSuiteStatusesTreatsUnmappedZeroRunWorkflowAsPending(t *testing.T) {
	githubActions := App{Id: 15368, Name: GithubActionsAppName, Slug: GithubActionsAppSlug}
	azurePipelines := App{Id: 9426, Name: AzurePipelinesAppName, Slug: AzurePipelinesAppSlug}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/check-suites"):
			zeroRunSuite := checkSuite(2, githubActions, CheckSuiteConclusionEmpty)
			zeroRunSuite.LatestCheckRunCount = 0
			writeJson(t, w, CheckSuites{
				Count: 2,
				CheckSuites: []CheckSuite{
					checkSuite(1, azurePipelines, CheckSuiteConclusionSuccess),
					zeroRunSuite,
				},
			})
		case strings.HasSuffix(req.URL.Path, "/actions/runs"):
			writeJson(t, w, WorkflowRuns{})
		default:
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL.String())
		}
	}))
	defer server.Close()

	client, err := NewGithubClient(server.URL, "", GithubActionsAppSlug, AzurePipelinesAppSlug)
	if err != nil {
		t.Fatal(err)
	}

	checkSuites, err := client.GetCheckSuiteStatuses(
		"https://api.github.com/repos/Azure/azure-dev/commits/abc123/check-suites")
	if err != nil {
		t.Fatal(err)
	}

	expectedIds := []int64{1, 2}
	if !reflect.DeepEqual(expectedIds, checkSuiteIds(checkSuites)) {
		t.Fatalf("expected suite IDs %v, got %v", expectedIds, checkSuiteIds(checkSuites))
	}
	if checkSuites[1].Conclusion != CheckSuiteConclusionEmpty {
		t.Fatalf("expected unmapped zero-run workflow to remain pending, got %q", checkSuites[1].Conclusion)
	}
}

func TestGetCheckSuiteStatusesReturnsWorkflowRunApiErrors(t *testing.T) {
	githubActions := App{Id: 15368, Name: GithubActionsAppName, Slug: GithubActionsAppSlug}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/check-suites"):
			writeJson(t, w, CheckSuites{
				Count:       1,
				CheckSuites: []CheckSuite{checkSuite(1, githubActions, CheckSuiteConclusionSuccess)},
			})
		case strings.HasSuffix(req.URL.Path, "/actions/runs"):
			http.Error(w, `{"message":"server error"}`, http.StatusInternalServerError)
		default:
			t.Fatalf("unexpected request: %s %s", req.Method, req.URL.String())
		}
	}))
	defer server.Close()

	client, err := NewGithubClient(server.URL, "", GithubActionsAppSlug)
	if err != nil {
		t.Fatal(err)
	}

	_, err = client.GetCheckSuiteStatuses(
		"https://api.github.com/repos/Azure/azure-dev/commits/abc123/check-suites")
	if err == nil {
		t.Fatal("expected workflow run API error")
	}
	apiError, ok := err.(*GithubApiError)
	if !ok || apiError.StatusCode != http.StatusInternalServerError {
		t.Fatalf("expected status 500 GithubApiError, got %T: %v", err, err)
	}
}

func writeJson(t *testing.T, w http.ResponseWriter, value interface{}) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Fatal(err)
	}
}
