# Check Enforcer

Table of Contents
=================

  * [Why did we create Check Enforcer?](#why-did-we-create-check-enforcer)
  * [Enabling Check Enforcer for a Repository](#enabling-check-enforcer-for-a-repository)
  * [Usage](#usage)
  * [Onboarding a New Service](#onboarding-a-new-service)
  * [PR Comment Commands](#pr-comment-commands)
  * [Need Help?](#need-help)
  * [Contributing](#contributing)
  * [Testing and Debugging](#testing-and-debugging)
     * [Build and Run](#build-and-run)
        * [Dependencies](#dependencies)
        * [Build the code](#build-the-code)
        * [Run code](#run-code)
        * [Run unit tests](#run-unit-tests)
        * [Simulate actions locally](#simulate-actions-locally)
        * [Test in the repository](#test-in-the-repository)


## Why did we create Check Enforcer?

The Azure SDK team maintains reusable libraries that developers use to access Azure services. These libraries are grouped together into a repository for each language/runtime. For example there are repositories for [Java](https://github.com/azure/azure-sdk-for-java), [.NET](https://github.com/azure/azure-sdk-for-net), [Python](https://github.com/azure/azure-sdk-for-python) and [JavaScript](https://github.com/azure/azure-sdk-for-javascript) - just to name a few.

Each repository contains a large number of separate libraries. Even though together these libraries constitute a single SDK, they ship separately on their own individual cadence as the underlying service evolves. As a result, we have separate build and release pipelines for say the KeyVault and the Event Hubs libraries in each repository.

Whilst Checks in GitHub are awesome, one of the limitations when setting up required checks is that you cannot make them required for just one specific path. We don't want to build all libraries for every checkin (that would take a long time and needlessly block teams if other libraries were having build reliability issues) - so we needed a way to work around it.

Check Enforcer is our solution. We use the built-in triggering w/ path filter options within Azure Pipelines (Check Enforcer is CI tool agnostic however) to control when a pipeline triggers, and we just use Check Enforcer to block until all triggered pipelines pass successfully. Each of those libraries can be optional - and you just make Check Enforcer the only required check in the repo.

## Enabling Check Enforcer for a Repository

1. Copy the following workflow files into your repo and check them into the main branch:
    - `../example-workflow.yaml` ([link](https://github.com/Azure/azure-sdk-actions/blob/main/example-workflow.yaml))
1. Create a pull request so that one of the above actions will run and post a status.
1. Add a new branch protection rule in your repository settings: `https://github.com/<org>/<repo>/settings/branches`
    - NOTE: The status must be posted at least once for github to show it as a branch protection rule to select, see the above step.
    - Enter the default branch or desired branch name pattern.
    - Check `Require status checks to pass before merging`, search for the status check
      `https://aka.ms/azsdk/checkenforcer` and select it.
    - Save changes

## Usage

Check Enforcer runs within a github actions context and is triggered by `check_suite completed`,
`workflow_run completed`, and `issue_comment created` events.

- `check_suite completed` behavior: When a pull request is created, github will show a pending status check for check enforcer based on the branch protection rule configured for the default branch (`main`). A check_suite is the github representation of all `check_runs` (e.g. pipeline jobs) associated with the head commit of the pull request branch. When all registered `check_runs` are completed, a `check_suite completed` event is triggered. The check enforcer github action will run at this time, evaluate the state of the `check_suite` and POST the corresponding state to the check enforcer `statuses` API endpoint for the pull request.
- `workflow_run completed` behavior: GitHub does not trigger `check_suite` workflows for check suites created by GitHub Actions. Repositories using GitHub Actions checks should trigger Check Enforcer from the relevant workflows using `workflow_run`. Check Enforcer reevaluates configured workflow completions on non-default branches, including manually dispatched or push-triggered runs associated with a pull request commit.
- `issue_comment created` behavior: When a comment is added to the pull request, check enforcer will check if that comment is a supported [command](#pr-comment-commands). If so, it will perform the corresponding behavior (reset, evaluate or override).

Check Enforcer requires every applicable Azure Pipelines and GitHub Actions workflow to pass. When the
same GitHub Actions workflow runs more than once for an unchanged commit, only its latest run number
and rerun attempt are evaluated. This prevents an obsolete workflow failure from blocking a later
successful run of that workflow.

To identify the latest GitHub Actions workflow invocation, the workflow token requires these permissions:

```yaml
permissions:
  actions: read
  checks: read
  pull-requests: write
  statuses: write
```

If `actions: read` is unavailable, Check Enforcer logs a warning and conservatively evaluates every
GitHub Actions check suite, preserving the previous behavior.

Add each GitHub Actions workflow that Check Enforcer should evaluate to the `workflow_run.workflows`
list in the Check Enforcer workflow. The `CI` name in `example-workflow.yaml` is a placeholder.

## Onboarding a New Service

Often, new services do not have validation pipelines associated with them, in order to bootstrap pipelines for a new service, you can issue the following command as a pull request comment:

```
/azp run prepare-pipelines
```

This will run a pipeline that analyzes the source tree and creates the pipelines necessary to build and validate your pull request. Once the pipeline has been created you can trigger the pipeline using the following comment:

```
/azp run [lang] - [service] - ci
```

For more detailed information about service onboarding see [pipeline setup docs]( https://dev.azure.com/azure-sdk/internal/_wiki/wikis/internal.wiki/55/Pipelines?anchor=creating-pipelines-for-new-services) (internal).

## PR Comment Commands

Check Enforcer supports a limited number of commands which can by issued via PR comments.

For available commands and a link to this doc:

```
/check-enforcer help
```

If Check Enforcer appears to be stuck you can add a comment as follows to re-evaluate the pull request checks:

```
/check-enforcer evaluate
```

From time to time, Check Enforcer may be blocking a merge because no-check runs are appropriate for the PR. In these cases, you can use the following command Check Enforcer rules and park the commit as successful:

```
/check-enforcer override
```

These are the only commands that Check Enforcer supports at this time.

## Need Help?

Check Enforcer is built primarily for use by the Azure SDK Engineering Systems teams for use within their mono-repositories. But we are happy for others to pick it up and start using it. If you have any issues feel free to log an issue on this GitHub repository and we'll do our best to help you out.

## Contributing

Got an idea for Check Enforcer? Great - a good way to start contributing is by creating an issue and discussing with us what you want to do. We are always happy to review unsolicited pull requests and if they match our goals for Check Enforcer we'll work with you to get it merged - but its probably better if you give us a heads up on what you want to achieve first.

## Testing and Debugging

### Build and Run

#### Dependencies

- [Install Go](https://go.dev/doc/install)
- [Install act](https://github.com/nektos/act#installation) - required if doing local github actions simulation
- [Install Docker](https://docs.docker.com/engine/install/) - required if using [act](https://github.com/nektos/act) for local testing.

#### Build the code

```
# Install dependencies
go mod tidy

# Build code
go build .
```

#### Run code

The main program takes a filepath argument that points to a github webhook event payload body. Example payloads can be found in the [github docs](https://docs.github.com/en/developers/webhooks-and-events/webhooks/webhook-events-and-payloads) or mock payloads in the `./testpayloads` directory (most examples in there are pulled from the github docs page).

```
go run . <path to payload>
```

#### Run unit tests

```
go test .
```

#### Simulate actions locally

To simulate how the program will run as a github action from a repository, you can use [act](https://github.com/nektos/act) to simulate github actions.

Move to the directory containing github workflows that reference this action:

```
cd <path to repository with .github/workflows/event.yaml resembling example-workflow.yaml>
```

Update the workflow file to point to the version of the code you are testing and push your changes:

```
jobs:
  event-handler:
    permissions:
      actions: read       # to identify the latest GitHub Actions workflow runs
      statuses: write      # to set status (azure/azure-sdk-actions)
      pull-requests: write # to read pull requests and write comments (azure/azure-sdk-actions)
      checks: read         # to read check status (azure/azure-sdk-actions)
    name: Handle ${{ github.event_name }} ${{ github.event.action }} event
    runs-on: ubuntu-latest
    steps:
      - uses: <fork>/azure-sdk-actions@<dev branch>
        with:
          token: ${{ secrets.GITHUB_TOKEN }}
```

Set github personal access token env variable if you want to test updates. See [Creating a personal access token](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/creating-a-personal-access-token)

```
GITHUB_TOKEN="<pat>"
```

Run [act](https://github.com/nektos/act). You need to pass a payload and a matching event trigger (e.g. `issue_comment`,
`check_suite`, `pull_request_target`):

```
# Override the base ubuntu-latest image with the golang image. The runner VMs in github actions already have golang installed.
act -s GITHUB_TOKEN=$GITHUB_TOKEN -P ubuntu-latest=golang -e <actions repo>/testpayloads/issue_comment_event.json issue_comment
```

#### Test in the repository

1. Set up two forked repositories, one for your changes to this action, and one for testing the github workflows.
    - For example, myusername/azure-sdk-actions and myusername/azure-sdk-test-repo
1. Update the workflow file in the relevant repository to point to the version of the code you are testing and push your changes:
    ```
    jobs:
      event-handler:
        permissions:
          actions: read       # to identify the latest GitHub Actions workflow runs
          statuses: write      # to set status (azure/azure-sdk-actions)
          pull-requests: write # to read pull requests and write comments (azure/azure-sdk-actions)
          checks: read         # to read check status (azure/azure-sdk-actions)
        name: Handle ${{ github.event_name }} ${{ github.event.action }} event
        runs-on: ubuntu-latest
        steps:
          - uses: <fork>/azure-sdk-actions@<dev branch>
            with:
              token: ${{ secrets.GITHUB_TOKEN }}
    ```
1. Check in the above github workflow changes to the fork with the workflow file, and push them to the main branch (github actions trigger only through main branch workflow or action files).
1. Create a dummy PR against the above fork with the main branch changes. From there you can do things like comment on
   the PR to trigger events and test changes you have made to your fork of the actions repo.
