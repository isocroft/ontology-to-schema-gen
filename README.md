A simple yet robust Golang program that reads a set of ontology references for any domain defined in YAML and converts them to schema definitions.

## The Problem

Every codebase eventually hits these walls and usually drifts off the stated requirement specification document(s):

| # | Problem | Symptom |
|---|---------|---------|
| 🏚️ | **God Interface** | `types/index.ts` has 1000+ lines, 50 optional fields. Every change is a gamble. |
| 🔄 | **Repeated Modeling** | Same "User" concept defined in TS interfaces, Zod schemas, SQL tables, API responses — all inconsistent. |
| 💥 | **Classification Chaos** | 10 boolean flags (`isAdmin`, `isPremium`, `isBanned`...) instead of a discriminated union. 2^n states. |
| 😰 | **Refactoring Fear** | No systematic framework for deciding `extends` vs composition vs union. All gut feeling. |
| 📖 | **Knowledge Loss** | Domain knowledge scattered across code comments and Slack messages. New devs need 3 weeks to onboard. |

**The root cause isn't bad code — it's a missing methodology.** You wouldn't build a house without blueprints. Why design a type system without a process?

## Getting Started

>Clone this repo, update dependencies (i.e. `go mod tidy`) and build the project (i.e. `make build`).

>Then, move the directory where your ontology YAML files are located into the repo project folder and run any of the commands below in a terminal.

```bash
$ ./dist/ontology-to-schema-gen \
    -input ./fleet-management-ontology \
    -output ./files
```

```bash
$ ./dist/ontology-to-schema-gen \
    -input ./fleet-management-ontology \
    -output ./files \
    -sql=true \
    -postgres=true \
    -sqlite=true \
    -mysql=true
```

```bash
$ ./dist/ontology-to-schema-gen \
    -input ./fleet-management-ontology \
    -output ./files \
    -dump-model=true
```

>To generate everything, from the example that comes with this repo:

```bash
$ ./dist/ontology-to-schema-gen \
    -input ./examples/fleet-management-ontology \
    -output ./files \
    -sql -tests -lean -strict
```

| Flag | Default | What it does |
| ---- | ------- | ------------ |
| `-openapi` | `true` | Writes `openapi.yaml` |
| `-sql` | `false` | Writes all three SQL files, unless a dialect is picked |
| `-postgres`, `-sqlite`, `-mysql` | `false` | Writes only the picked dialect(s); `-sql` is optional then |
| `-tests` | `false` | Writes unit and property tests (needs a specification, see below) |
| `-lean` | `false` | Writes Lean 4 proofs (needs a specification, see below) |
| `-strict` | `false` | Stops when there are warnings; meant for CI |
| `-infer-inverses` | `true` | Pairs relationships that are written from both sides |
| `-name` | manifest name | Title used in the generated files |
| `-warnings` | `true` | Shows notes and warnings |
| `-dump-model` | `false` | Writes `ontology-model.json` |

>Write boolean flags as `-sql` or `-sql=true`, never `-sql true`.

## Generated Output

>Default folder name from optional command-line arguments (**generated**); every file except `openapi.yaml` is optional:
```
generated/
├── ontology-model.json
├── openapi.yaml
├── postgres.sql
├── sqlite.sql
├── mysql.sql
├── lean/
│   └── Ontology.lean
└── verification/
    ├── model.ts            the specification as code
    ├── rules.ts
    ├── driver.ts           connects the tests to your software
    ├── unit.test.ts
    ├── property.test.ts
    ├── package.json
    └── tsconfig.json
```

## Specification and Verification

When A.I. writes most of the code, two things are left for people: saying **what** the software must do, and checking **that** it does. This program supports both, and derives the second from the first.

```
 SPECIFICATION (written by you)              VERIFICATION (generated)

 entities, enums      what exists      ──▶   SQL + OpenAPI
 characteristics      what must hold   ──▶   CHECK constraints, property tests, Lean theorems
 behaviours           what may change  ──▶   API paths, unit tests, property tests, Lean theorems
                                       ──▶   built-in check on every run
```

### Characteristics

What must **always** hold for an entity. One file per entity, e.g. `characteristics/tricycle.yml`:

```yaml
characteristic:
  entity: Tricycle

  invariants:
    not_in_service_when_fully_damaged: not (state == in_service and condition == fully_damaged)

  lifecycle:
    property: state
    initial: idle
    terminal: [retired]
    transitions:
      idle: [in_service, impounded, retired]
      in_service: [idle, impounded]
      impounded: [idle, retired]

  immutable: [vehicle_identification_number]
```

`uniqueness` covers rules over many rows, such as "a rider can only be assigned to one tricycle at a time":

```yaml
  uniqueness:
    one_open_assignment_per_rider:
      on: [utilizes.Rider]      # a property, a relationship or `relationship.Target`
      when: ends_at is null     # optional
```

### Behaviours

What **changes** an entity, who may do it and when. One file per behaviour, e.g. `behaviours/retire_tricycle.yml`:

```yaml
behaviour:
  name: RetireTricycle
  entity: Tricycle
  context: FleetOperation             # optional; the tag in OpenAPI; architectural logical boundary
  actors: [ACTOR_ADMIN]               # must be listed under `actors` in ontology.yml, if that exists

  http:                               # optional; becomes a path in OpenAPI
    method: POST
    path: /api/v1/fleet/vehicles/{vehicleId}/retire

  requires:                           # otherwise it is rejected
    is_off_the_road: state in [idle, impounded]

  effects:                            # anything not listed stays the same
    state: retired

  examples:                           # each one becomes a unit test
    - name: a tricycle in service can not be retired
      given: { state: in_service, condition: operable, capacity_kg: 250 }
      rejected: true
```

Also available: `kind: create`, `input` (same notation as `properties`), `ensures` (what must be true afterwards; `old.state` is the value before), `idempotent: true` (a retry is accepted and changes nothing) and `emits`.

### The rule language

| Rule | Meaning |
| ---- | ------- |
| `state == idle`, `state != idle` | Null is an ordinary value here |
| `size < 10`, `<=`, `>`, `>=` | For numbers and moments; false when either side is null |
| `ends_at is null`, `ends_at is not null` | |
| `state in [idle, retired]`, `not in` | |
| `and`, `or`, `not`, `implies`, `( )` | `implies` binds loosest, then `or`, `and`, `not` |
| `input.x`, `old.x` | Input of a behaviour; value before it ran (`ensures` and `effects`) |

Put text in quotes: `note == 'closed'`. A rule is always true or false, never "unknown", and means the same in SQL, TypeScript, Lean and the built-in check.

### The built-in check

Every run checks the specification against itself first. If a behaviour can break an invariant, leave the lifecycle corrupted, contradict one of its examples or never run at all, nothing is generated and you get a counterexample:

```
SPEC ERROR: WriteOffTricycle: breaks invariant 'not_in_service_when_fully_damaged' (...)
    counterexample: {capacity_kg=1, condition=operable, state=in_service, ...} -> {..., condition=fully_damaged, state=in_service, ...}
```

### Unit and property tests

```bash
$ cd files/verification && npm install && npm test
```

Out of the box the tests run against the specification itself. To test **your** software, in any language, write a driver and point to it:

```ts
// http-driver.ts
import type { Driver } from "./driver";

export const driver: Driver = {
  async execute({ behaviour, actor, given, input }) {
    // 1. Store an entity in the `given` state (`null` when the behaviour creates one)
    // 2. Perform `behaviour` as `actor`, e.g. with an HTTP request
    // 3. Read the entity back
    return { accepted: true, state: {} }; // or { accepted: false }
  },
};
```

```bash
$ SPEC_DRIVER=./http-driver.ts npm test
```

The same tests are now integration tests. The random input follows the constraints of each property (`REGEX`, `E.164`, `URI`, `PRECISION`, `MIN`, `MAX`, `MIN_LENGTH`, `MAX_LENGTH`), so your API's own validation does not refuse it. Moments are plain numbers in `given`, `input` and `state`, so the driver converts them. `SPEC_RUNS` sets how many random cases each property gets (100 by default).

>Keep your driver outside of the generated files, or under another name; the files listed above are overwritten.

### Lean proofs

```bash
$ lean files/lean/Ontology.lean
```

No output means that everything is proven, for all states and inputs rather than a sample. The last theorem of each entity is the one that matters most: `always_valid`, no sequence of behaviours can ever produce an invalid entity. Needs [Lean 4](https://lean-lang.org) (checked with 4.15.0) and no other libraries.

### What this does not cover

- Lean proves that the **specification** is consistent, not that your software follows it. That is what the tests with a driver are for.
- A behaviour changes one entity. Rules over several entities ("starting a trip puts its assignment on trip") can not be written yet.
- `uniqueness` is enforced by the SQL schema only; the tests and proofs look at one entity at a time.
- SQLite has no regular expressions, so `REGEX` and `E.164` are not enforced there.
- Lifecycle transitions are checked by the tests and proofs; the SQL schema only enforces the list of states.

## Writing entities

Next to `type`, `unique` and `constraint`, a property takes `nullable`, `default` and `description`. Without `nullable` a column stays optional.

| Constraint | Example | OpenAPI | SQL |
| ---------- | ------- | ------- | --- |
| `REGEX` | `[REGEX:/^[A-Z]{3}$/]` | `pattern` | `CHECK` (not SQLite) |
| `URI` | `[URI:email]` | `format` | |
| `E.164` | `[E.164:phone]` | `pattern` | `CHECK` (not SQLite) |
| `JSON` | ``[JSON: `{ "lat": number, "note"?: string }`]`` | `object` with properties | `JSONB` / `JSON` / `TEXT` |
| `PRECISION` | `[PRECISION: 10, 2]` | `minimum`, `maximum` | `NUMERIC(10, 2)` |
| `MIN`, `MAX` | `[MIN: 0, MAX: 100]` | `minimum`, `maximum` | `CHECK` |
| `MIN_LENGTH`, `MAX_LENGTH` | `[MAX_LENGTH: 40]` | `minLength`, `maxLength` | `CHECK` |

Relationships written from both sides are stored once. When there is exactly one relationship in each direction they are paired automatically; the program prints a note for each pair. To decide for yourself:

- `inverse_of: works_for` pairs two relationships. In a one-to-one link the **other** side gets the foreign key.
- `inverse_of: none` keeps a relationship on its own.
- `through: Assignment` says that another entity already records it, so nothing extra is stored.

## Step-by-Step Automation Pipeline for Development Workflow.

1. **Map Ontology to OpenAPI YAML**

**ontology-to-schema-gen** makes use of the ontology provided on the command-line (e.g., entities, properties, enums, behaviours, relationships) to programmatically convert these ontology structures into valid OpenAPI v3.0.3 component schemas (components/schemas) saved as an `openapi.yaml` file.

2. **Generate TypeScript Types**

Subsequently, the CLI app from [**OpenAPI TypeScript**](https://www.npmjs.com/package/openapi-typescript) can be employed to read your generated OpenAPI YAML file and output typed interfaces. Run the transformation command in your terminal or build script as follows:

```bash
$ npx openapi-typescript ./files/openapi.yaml -o generated-models.ts
```

>Use the code above with some caution.

3. **Automate with File Watchers or CI/CD**

   - **Local Development**: Use a file watcher like `chokidar-cli` or `nodemon` to watch your ontology YAML folder. Trigger your custom script and the _openapi-typescript_ compiler automatically whenever a file changes.
   
   - **CI/CD Pipeline**: Add a build step in GitHub Actions/CircleCI or your local `package.json` scripts to run the conversion before compilation or testing, ensuring your TypeScript definitions never drift from your source ontology.

### Running the  project

- `make build`: builds the program. It only rebuilds when a Go file, a template, go.mod or go.sum changes.
- `make test`: runs the Go tests. test-race and cover are also there if you need them.
- `make verify`: regenerates everything from the example in strict mode, then runs the generated TypeScript tests and checks the Lean proofs.
- `make ci`: runs the format check, go vet, the Go tests and verify. This is the one for a CI pipeline.
- `make clean`: removes the program and everything it generated.
- `make prove`: runs all the rules for the spec using LEAN to prove the specification.

>[!NOTE]
>Running `make` with no target lists them all.

You can change the input and output folders, and how many random cases the property tests try:

```bash
make generate INPUT=../fleet-management-ontology OUTPUT=out
make test-spec SPEC_RUNS=1000 SPEC_DRIVER=./http-driver.ts
```

Now, `SPEC_DRIVER` points the generated tests at your (say Laravel/Rails/Fastify/Masonite/Django/Pheonix/AdonisJS/ API) service (which implements the spec) instead of the specification itself.

`make prove` needs **Lean 4**. If Lean isn't installed, it stops and says so. If Lean isn't on your PATH, give its location with LEAN=/path/to/lean. `npm install` runs only the first time the tests are needed.

### TODOS

1. Behaviours that change more than one entity, and rules between entities.
2. Triggers/Check constraints that enforce the lifecycle in SQL.
3. Read operations (`GET`) in OpenAPI; behaviours only describe changes.
