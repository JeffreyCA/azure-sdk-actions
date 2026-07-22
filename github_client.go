package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type GithubClient struct {
	client     *http.Client
	token      string
	BaseUrl    url.URL
	AppTargets []string
}

type GithubApiError struct {
	StatusCode int
	Body       string
}

func (e *GithubApiError) Error() string {
	return fmt.Sprintf("received http error %d: %s", e.StatusCode, e.Body)
}

func NewGithubClient(baseUrl string, token string, appTargets ...string) (*GithubClient, error) {
	u, err := url.Parse(baseUrl)
	if err != nil {
		return nil, err
	}
	return &GithubClient{
		client:     &http.Client{},
		BaseUrl:    *u,
		token:      token,
		AppTargets: appTargets,
	}, nil
}

func (gh *GithubClient) setHeaders(req *http.Request) {
	req.Header.Add("Accept", "application/vnd.github.v3+json")
	req.Header.Add("Authorization", fmt.Sprintf("token %s", gh.token))
}

func (gh *GithubClient) getUrl(target string) (*url.URL, error) {
	targetUrl, err := url.Parse(target)
	if err != nil {
		return nil, err
	}

	targetUrl.Scheme = gh.BaseUrl.Scheme
	targetUrl.Host = gh.BaseUrl.Host
	return targetUrl, nil
}

func (gh *GithubClient) SetStatus(statusUrl string, status StatusBody) error {
	body, err := json.Marshal(status)
	if err != nil {
		return err
	}

	target, err := gh.getUrl(statusUrl)
	if err != nil {
		return err
	}

	reader := bytes.NewReader(body)

	req, err := http.NewRequest("POST", target.String(), reader)
	if err != nil {
		return err
	}

	gh.setHeaders(req)

	_, err = gh.request(req)
	if err != nil {
		return err
	}

	return nil
}

func (gh *GithubClient) GetPullRequest(pullsUrl string) (PullRequest, error) {
	target, err := gh.getUrl(pullsUrl)
	if err != nil {
		return PullRequest{}, err
	}

	req, err := http.NewRequest("GET", target.String(), nil)
	if err != nil {
		return PullRequest{}, err
	}

	gh.setHeaders(req)

	data, err := gh.request(req)
	if err != nil {
		return PullRequest{}, err
	}

	pr := PullRequest{}
	if err = json.Unmarshal(data, &pr); err != nil {
		return PullRequest{}, err
	}

	return pr, nil
}

func (gh *GithubClient) FilterCheckSuiteStatuses(checkSuites []CheckSuite) []CheckSuite {
	filteredCheckSuites := []CheckSuite{}

	for _, cs := range checkSuites {
		// Ignore auxiliary checks we don't control, e.g. Microsoft Policy Service.
		// Github creates a check suite for each app with checks:write permissions,
		// so also ignore any check suites with 0 check runs posted
		//
		// TODO: in the case where a check run isn't posted from azure pipelines due to invalid yaml, will this
		// show up as 0 check runs? If so, how do we differentiate between the following so we don't submit a passing status:
		//    1. Github Actions CI intended, Azure Pipelines CI NOT detected
		//    2. Github Actions CI intended, Azure Pipelines CI intended, Azure Pipelines CI invalid yaml
		if gh.IsTargetApp(cs.App) &&
			(cs.LatestCheckRunCount > 0 || isGithubActionsCheckSuite(cs)) {
			filteredCheckSuites = append(filteredCheckSuites, cs)
		}
	}

	return filteredCheckSuites
}

func (gh *GithubClient) IsTargetApp(app App) bool {
	for _, target := range gh.AppTargets {
		if app.Slug == target || app.Name == target {
			return true
		}
	}
	return false
}

func (gh *GithubClient) targetsGithubActions() bool {
	return gh.IsTargetApp(App{Name: GithubActionsAppName, Slug: GithubActionsAppSlug})
}

func isGithubActionsCheckSuite(checkSuite CheckSuite) bool {
	return checkSuite.App.Slug == GithubActionsAppSlug || checkSuite.App.Name == GithubActionsAppName
}

type workflowRunKey struct {
	WorkflowId int64
	Event      string
}

func isNewerWorkflowRun(candidate WorkflowRun, current WorkflowRun) bool {
	if candidate.RunNumber != current.RunNumber {
		return candidate.RunNumber > current.RunNumber
	}
	if candidate.RunAttempt != current.RunAttempt {
		return candidate.RunAttempt > current.RunAttempt
	}
	return candidate.Id > current.Id
}

func filterLatestGithubActionsCheckSuites(checkSuites []CheckSuite, workflowRuns []WorkflowRun) []CheckSuite {
	runsByCheckSuite := map[int64]WorkflowRun{}
	latestRuns := map[workflowRunKey]WorkflowRun{}

	for _, run := range workflowRuns {
		if run.CheckSuiteId == 0 || run.WorkflowId == 0 {
			continue
		}

		runsByCheckSuite[run.CheckSuiteId] = run
		key := workflowRunKey{WorkflowId: run.WorkflowId, Event: run.Event}
		current, ok := latestRuns[key]
		if !ok || isNewerWorkflowRun(run, current) {
			latestRuns[key] = run
		}
	}

	latestCheckSuiteIds := map[int64]bool{}
	for _, run := range latestRuns {
		latestCheckSuiteIds[run.CheckSuiteId] = true
	}

	filteredCheckSuites := []CheckSuite{}
	availableCheckSuiteIds := map[int64]bool{}
	for _, checkSuite := range checkSuites {
		availableCheckSuiteIds[checkSuite.Id] = true

		if !isGithubActionsCheckSuite(checkSuite) {
			filteredCheckSuites = append(filteredCheckSuites, checkSuite)
			continue
		}

		run, found := runsByCheckSuite[checkSuite.Id]
		if !found || latestCheckSuiteIds[checkSuite.Id] {
			filteredCheckSuites = append(filteredCheckSuites, checkSuite)
			continue
		}

		fmt.Printf(
			"Ignoring superseded GitHub Actions check suite %d for workflow %d run %d attempt %d.\n",
			checkSuite.Id,
			run.WorkflowId,
			run.RunNumber,
			run.RunAttempt)
	}

	for _, run := range latestRuns {
		if availableCheckSuiteIds[run.CheckSuiteId] {
			continue
		}

		fmt.Printf(
			"Latest GitHub Actions check suite %d for workflow %d run %d attempt %d is not available; treating it as pending.\n",
			run.CheckSuiteId,
			run.WorkflowId,
			run.RunNumber,
			run.RunAttempt)
		filteredCheckSuites = append(filteredCheckSuites, CheckSuite{
			Id:         run.CheckSuiteId,
			Conclusion: CheckSuiteConclusionEmpty,
			App: App{
				Name: GithubActionsAppName,
				Slug: GithubActionsAppSlug,
			},
		})
	}

	return filteredCheckSuites
}

func (gh *GithubClient) GetCheckSuiteStatuses(checkSuiteUrl string) ([]CheckSuite, error) {
	target, err := gh.getUrl(checkSuiteUrl)
	if err != nil {
		return []CheckSuite{}, err
	}

	checkSuites, err := gh.getCheckSuites(target)
	if err != nil {
		return []CheckSuite{}, err
	}

	filteredCheckSuites := gh.FilterCheckSuiteStatuses(checkSuites)
	if !gh.targetsGithubActions() {
		return filteredCheckSuites, nil
	}

	workflowRunsUrl, err := getWorkflowRunsUrl(target)
	if err != nil {
		return []CheckSuite{}, err
	}

	workflowRuns, err := gh.getWorkflowRuns(workflowRunsUrl)
	if err != nil {
		var apiError *GithubApiError
		if errors.As(err, &apiError) && apiError.StatusCode == http.StatusForbidden {
			fmt.Println(
				"WARNING: Unable to read GitHub Actions workflow runs. " +
					"Grant 'actions: read' to ignore superseded workflow runs.")
			return filteredCheckSuites, nil
		}
		return []CheckSuite{}, err
	}

	return filterLatestGithubActionsCheckSuites(filteredCheckSuites, workflowRuns), nil
}

func getWorkflowRunsUrl(checkSuiteUrl *url.URL) (*url.URL, error) {
	const commitsSegment = "/commits/"
	const checkSuitesSuffix = "/check-suites"

	if !strings.HasSuffix(checkSuiteUrl.Path, checkSuitesSuffix) {
		return nil, fmt.Errorf("invalid check suites URL: %s", checkSuiteUrl.String())
	}

	commitPath := strings.TrimSuffix(checkSuiteUrl.Path, checkSuitesSuffix)
	commitsIndex := strings.LastIndex(commitPath, commitsSegment)
	if commitsIndex < 0 {
		return nil, fmt.Errorf("invalid check suites URL: %s", checkSuiteUrl.String())
	}

	headSha := strings.TrimPrefix(commitPath[commitsIndex:], commitsSegment)
	if headSha == "" || strings.Contains(headSha, "/") {
		return nil, fmt.Errorf("invalid check suites URL: %s", checkSuiteUrl.String())
	}

	workflowRunsUrl := *checkSuiteUrl
	workflowRunsUrl.Path = commitPath[:commitsIndex] + "/actions/runs"
	query := workflowRunsUrl.Query()
	query.Set("head_sha", headSha)
	query.Set("per_page", "100")
	workflowRunsUrl.RawQuery = query.Encode()
	return &workflowRunsUrl, nil
}

func (gh *GithubClient) getCheckSuites(target *url.URL) ([]CheckSuite, error) {
	checkSuites := []CheckSuite{}
	nextUrl := addPerPage(target)

	for nextUrl != nil {
		req, err := http.NewRequest("GET", nextUrl.String(), nil)
		if err != nil {
			return []CheckSuite{}, err
		}
		gh.setHeaders(req)

		data, headers, err := gh.requestWithHeaders(req)
		if err != nil {
			return []CheckSuite{}, err
		}

		page := CheckSuites{}
		if err = json.Unmarshal(data, &page); err != nil {
			return []CheckSuite{}, err
		}
		checkSuites = append(checkSuites, page.CheckSuites...)

		nextUrl, err = getNextUrl(headers)
		if err != nil {
			return []CheckSuite{}, err
		}
		if nextUrl != nil {
			nextUrl, err = gh.getUrl(nextUrl.String())
			if err != nil {
				return []CheckSuite{}, err
			}
		}
	}

	return checkSuites, nil
}

func (gh *GithubClient) getWorkflowRuns(target *url.URL) ([]WorkflowRun, error) {
	workflowRuns := []WorkflowRun{}
	nextUrl := target

	for nextUrl != nil {
		req, err := http.NewRequest("GET", nextUrl.String(), nil)
		if err != nil {
			return []WorkflowRun{}, err
		}
		gh.setHeaders(req)

		data, headers, err := gh.requestWithHeaders(req)
		if err != nil {
			return []WorkflowRun{}, err
		}

		page := WorkflowRuns{}
		if err = json.Unmarshal(data, &page); err != nil {
			return []WorkflowRun{}, err
		}
		workflowRuns = append(workflowRuns, page.WorkflowRuns...)

		nextUrl, err = getNextUrl(headers)
		if err != nil {
			return []WorkflowRun{}, err
		}
		if nextUrl != nil {
			nextUrl, err = gh.getUrl(nextUrl.String())
			if err != nil {
				return []WorkflowRun{}, err
			}
		}
	}

	return workflowRuns, nil
}

func addPerPage(target *url.URL) *url.URL {
	pagedUrl := *target
	query := pagedUrl.Query()
	query.Set("per_page", "100")
	pagedUrl.RawQuery = query.Encode()
	return &pagedUrl
}

func getNextUrl(headers http.Header) (*url.URL, error) {
	for _, link := range strings.Split(headers.Get("Link"), ",") {
		parts := strings.Split(strings.TrimSpace(link), ";")
		isNext := false
		for _, parameter := range parts[1:] {
			if strings.TrimSpace(parameter) == `rel="next"` {
				isNext = true
				break
			}
		}
		if !isNext {
			continue
		}

		target := strings.TrimSpace(parts[0])
		if len(target) < 2 || target[0] != '<' || target[len(target)-1] != '>' {
			return nil, fmt.Errorf("invalid next page link: %s", link)
		}
		return url.Parse(target[1 : len(target)-1])
	}

	return nil, nil
}

func (gh *GithubClient) CreateIssueComment(commentsUrl string, body string) error {
	target, err := gh.getUrl(commentsUrl)
	if err != nil {
		return err
	}

	fmt.Println("Creating new issue comment with contents:")
	fmt.Println("=====================================")
	fmt.Println(body)
	fmt.Println("=====================================")

	reqBody, err := NewIssueCommentBody(body)
	if err != nil {
		return err
	}

	req, err := http.NewRequest("POST", target.String(), bytes.NewReader(reqBody))
	if err != nil {
		return err
	}

	gh.setHeaders(req)

	_, err = gh.request(req)
	return err
}

func (gh *GithubClient) request(req *http.Request) ([]byte, error) {
	data, _, err := gh.requestWithHeaders(req)
	return data, err
}

func (gh *GithubClient) requestWithHeaders(req *http.Request) ([]byte, http.Header, error) {
	gh.logRequest(req)

	resp, err := gh.client.Do(req)
	if err != nil {
		return []byte{}, nil, err
	}

	defer resp.Body.Close()
	gh.logResponse(resp)
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return []byte{}, resp.Header, err
	}

	if resp.StatusCode >= 400 {
		fmt.Println("Error Response:")
		fmt.Println(fmt.Sprintf("%s", data))
		return []byte{}, resp.Header, &GithubApiError{
			StatusCode: resp.StatusCode,
			Body:       string(data),
		}
	}

	return data, resp.Header, nil
}

// logRequest logs the outgoing API call in the format:
//
//	[github] GET https://api.github.com/... {"body":"..."}
func (gh *GithubClient) logRequest(req *http.Request) {
	body := ""
	if req.GetBody != nil {
		if reader, err := req.GetBody(); err == nil {
			defer reader.Close()
			if data, err := io.ReadAll(reader); err == nil {
				body = string(data)
			}
		}
	}

	fmt.Println(fmt.Sprintf("[github] %s %s %s", req.Method, req.URL.String(), body))
}

// logResponse extracts the rate limit headers from a response and logs them,
// prefixed by the response status, in the format:
//
//	[github] status: 201, load: 1%, used: 105, remaining: 14895, reset: 00:19:31
//
// load is the ratio of used requests to the requests that should have been
// available by now if usage were spread evenly across the rate limit window. A
// load over 100% means we are predicted to hit the limit before it resets.
func (gh *GithubClient) logResponse(resp *http.Response) {
	limitHeader := resp.Header.Get("x-ratelimit-limit")
	remainingHeader := resp.Header.Get("x-ratelimit-remaining")
	resetHeader := resp.Header.Get("x-ratelimit-reset")

	if limitHeader == "" || remainingHeader == "" || resetHeader == "" {
		fmt.Println("[github] missing ratelimit header(s) in response")
		return
	}

	limit, err := strconv.Atoi(limitHeader)
	if err != nil {
		fmt.Println("[github] invalid x-ratelimit-limit header:", limitHeader)
		return
	}
	remaining, err := strconv.Atoi(remainingHeader)
	if err != nil {
		fmt.Println("[github] invalid x-ratelimit-remaining header:", remainingHeader)
		return
	}
	resetUnix, err := strconv.ParseInt(resetHeader, 10, 64)
	if err != nil {
		fmt.Println("[github] invalid x-ratelimit-reset header:", resetHeader)
		return
	}

	used := limit - remaining

	now := time.Now()
	reset := time.Unix(resetUnix, 0)

	// The rate limit window is one hour, so it started one hour before reset.
	start := reset.Add(-time.Hour)
	elapsed := now.Sub(start)
	// Guard against clock skew causing time <1s or >1h
	if elapsed < time.Second {
		elapsed = time.Second
	} else if elapsed > time.Hour {
		elapsed = time.Hour
	}

	elapsedFraction := elapsed.Seconds() / time.Hour.Seconds()

	// Example: If limit is 1000, and 6 minutes have elapsed (10% of 1 hour),
	// availableLimit will be 100 (10% of total).
	availableLimit := float64(limit) * elapsedFraction
	// guard against very small limit causing divide-by-zero
	if availableLimit < 1 {
		availableLimit = 1
	}

	// If load is > 100%, we are "running hot" and predicted to hit the limit
	// before reset. Keep load < 50% for a safety margin.
	load := float64(used) / availableLimit

	fmt.Println(fmt.Sprintf("[github] status: %d, load: %s, used: %d, remaining: %d, reset: %s",
		resp.StatusCode, toPercent(load), used, remaining, formatDuration(getDuration(now, reset))))
}
