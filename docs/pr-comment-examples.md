# PR comment examples

Rendered by `--markdown` on the test estate: 8 units on real AWS, with dependencies declared in `_envcommon` includes and through `read_terragrunt_config`. The change renames the SQS queue in `platform`. The blast examples ran between two commits; their titles show `main` here for readability.

## affected --plan (CI plans the changed unit)

````markdown
<!-- tgreach -->
### tgreach: downstream of `platform`

**3 units downstream**

Of the 7 units that depend on the change, tgreach leaves out 4 (`audit`, `consumer-a`, `consumer-a2`, `reader`): they consume nothing that changed. A run by the dependency graph (`run --all` with dependents) would plan all 7.

**Outputs changing:** `queue_arn`, `queue_url`

#### Downstream (3)
- `consumer-b`
- `consumer-b2`
- `service`


_advisory: value-coupled references, external code and drift are not modelled_
````

## blast --since (git diff only, no cloud access)

````markdown
<!-- tgreach -->
### tgreach: blast of `deep` since `main`

**3 units downstream**

Of the 7 units that depend on the change, tgreach leaves out 4 (`audit`, `consumer-a`, `consumer-a2`, `reader`): they consume nothing that changed. A run by the dependency graph (`run --all` with dependents) would plan all 7.

**Changed units:** `platform`

#### Downstream (3)
- `consumer-b`
- `consumer-b2`
- `service`

<details><summary>Resources in the blast (4)</summary>

- `consumer-b`: `aws_ssm_parameter.this`
- `consumer-b2`: `aws_ssm_parameter.this`
- `platform`: `aws_sqs_queue.events`
- `service`: `aws_sns_topic_subscription.this`

</details>


_advisory: value-coupled references, external code and drift are not modelled_
````

## Nothing downstream (a parameter value that no other unit reads)

````markdown
<!-- tgreach -->
### tgreach: blast of `deep` since `main`

**Nothing downstream.** No other unit consumes what changed.

**Changed units:** `platform`

<details><summary>Resources in the blast (1)</summary>

- `platform`: `aws_ssm_parameter.config`

</details>


_advisory: value-coupled references, external code and drift are not modelled_
````
