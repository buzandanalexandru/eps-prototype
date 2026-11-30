# scale-proof Specification

## Purpose
Proves, honestly, how EPS handles a 100,000-fan on-sale in 10 minutes: a deployable chart with autoscaling, measured per-instance load results with their method, the scaling maths built on them, a roadmap of what comes next, and a roll-up showing every specified behaviour is tested.

## Requirements

### Requirement: One chart deploys the data plane
The system SHALL install every Go service (gateway, core, worker, fake providers, simulator) and Redis on a Kubernetes cluster from the one Helm chart in the repository, with resource requests and limits, readiness and liveness checks, pods spread over nodes, and a disruption budget for every Deployment.

#### Scenario: Fresh install
- **WHEN** the chart is installed into an empty namespace on the cluster
- **THEN** every deployment becomes ready and the gateway and core health endpoints answer
- Test: manual check on the deployed preview (CI's helm upgrade --atomic --wait for the PR namespace, and load/run.sh up into the empty namespace eps-load)

#### Scenario: Node drained during a sale
- **WHEN** a node running gateway or core pods is drained in production
- **THEN** the disruption budget lets at most one pod of each go at a time, and the autoscaler's floor of two keeps at least one of each ready
- Test: deploy/helm/eps/hpa.test.sh

### Requirement: Gateway and core scale out under load
The system SHALL scale the gateway and the core horizontally on CPU use in production (2 to 4 pods each, at 60% of requests), scaling up without delay and scaling down only after 5 minutes of lower load, one pod a minute.

#### Scenario: Load beyond one pod
- **WHEN** checkout load drives one core pod's CPU past its target
- **THEN** the autoscaler adds core pods within 2 minutes and the run records the replica count over time
- Test: load/checkout.js

#### Scenario: Short dip in load
- **WHEN** load falls for 2 minutes and then rises again
- **THEN** no pods are removed during the dip (scale-down waits 5 minutes)
- Test: deploy/helm/eps/hpa.test.sh

### Requirement: Per-instance throughput is measured
The system SHALL have k6 load tests, run inside the cluster against a load-test namespace (never production), that find the highest stepped rate one gateway pod and one core pod handle within the thresholds (p95 under 150 ms for the waiting room and 300 ms for each checkout call, errors under 1%, every order paid).

#### Scenario: Gateway queue capacity
- **WHEN** the queue test steps up joins and position polls against one gateway pod
- **THEN** the result records each step's p95, errors and reached rate, and the highest step that met all thresholds as the gateway's per-pod maximum
- Test: load/queue.js

#### Scenario: Checkout capacity
- **WHEN** the checkout test steps up fans taking holds and paying at simulated provider A against one core pod
- **THEN** the result records the highest orders per second that met all thresholds, the requests per order, and that no order was paid twice
- Test: load/checkout.js

### Requirement: Correct under payment failure
The system SHALL keep charging each order at most once and keep selling while one fake provider fails completely during a load test.

#### Scenario: Provider A fails mid-run
- **WHEN** provider A starts failing every charge partway through a steady checkout load
- **THEN** new payments move to provider B, the providers' successful charges equal the paid orders, and the pay p95 before, during and after the switch is recorded
- Test: load/failover.js

### Requirement: Results recorded with their method
The system SHALL store every load-test result in the repository with its date, commit, image, chart, replicas, node size, limits, database and provider settings, and SHALL show only numbers taken from those stored results.

#### Scenario: Numbers on the page come from results
- **WHEN** the scale page is built
- **THEN** every measured number on it equals the value in the stored result it cites, and the page shows that result's date and setup
- Test: apps/web/tests/unit/scale-results.test.ts

### Requirement: Scaling maths to 100k in 10 minutes
The system SHALL calculate, from the measured per-pod numbers, the gateway and core pods needed for 100,000 fans in 10 minutes (167 orders per second on average, planned at twice that), the queue clearing time at the safe admission rate, and which shared limit binds first.

#### Scenario: Pods needed
- **WHEN** the measured core maximum is 120 orders per second per pod at 6 requests per order
- **THEN** the maths shows ceil(333 × 6 ÷ (720 × 0.6)) = 5 core pods, with each input visible
- Test: apps/web/tests/unit/scale-maths.test.ts

#### Scenario: Queue clearing time
- **WHEN** the admission rate is set to 300 fans per second
- **THEN** the page shows that 100,000 fans clear the queue in about 6 minutes
- Test: apps/web/tests/unit/scale-maths.test.ts

### Requirement: Honest labels
The system SHALL label every figure on the scale page as Measured, Simulated or Calculated, and SHALL state that no real 100,000-client test was run.

#### Scenario: Labels and statement
- **WHEN** a visitor opens `/scale` in Romanian or English
- **THEN** each figure carries one of the three labels and the statement about the method is visible above the figures
- Test: apps/web/tests/e2e/scale-page.spec.ts

### Requirement: Roadmap page
The system SHALL serve a public `/roadmap` page in Romanian and English listing the Vision items (refunds and cancellation first), the items cut in review, the out-of-scope items and the prototype's known limits, each with a short reason and none linking to a screen.

#### Scenario: Refunds named as next
- **WHEN** a visitor opens `/roadmap`
- **THEN** refunds and cancellation appear first under Next with the reason that they follow the payment flow, and the cut and out-of-scope items appear in their own sections
- Test: apps/web/tests/e2e/roadmap.spec.ts

### Requirement: Every scenario names an existing test
The system SHALL check on every pull request that each scenario in the specs ends with a test line naming a test file that exists or a described manual check, and SHALL show the counts of scenarios, automated tests, manual checks and suite results on the scale page.

#### Scenario: Missing test file
- **WHEN** a scenario's test line names a file that does not exist
- **THEN** the check fails and lists the scenario and the missing path
- Test: apps/web/tests/unit/spec-coverage.test.ts

#### Scenario: Roll-up shown
- **WHEN** the scale page is built from the committed roll-up, which CI checks against the specs
- **THEN** the page shows the scenario and test counts from it
- Test: apps/web/tests/e2e/scale-page.spec.ts

### Requirement: Outbox clean-up stays off the hot path
The system SHALL delete relayed outbox events older than 7 days at most once a minute per organiser, not after every relayed batch, so the clean-up does not load the database during a sale.

#### Scenario: Purge once a minute
- **WHEN** the relay publishes several batches for one organiser within a minute
- **THEN** old relayed events are deleted on the first batch only, and again once a minute has passed
- Test: services/internal/outbox/relay_test.go
