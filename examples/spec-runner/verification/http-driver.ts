// [Modified] verification/http-driver.ts
import type { Driver, Values } from "./driver";
import { behaviours, entities } from "./model";
import type { Field } from "./rules";

const API = process.env.API_URL ?? "http://localhost:8000";

async function call(method: string, path: string, body?: unknown, token?: string) {
  const response = await fetch(API + path, {
    method,
    headers: {
      Accept: "application/json",
      "Content-Type": "application/json",
      ...(token ? { Authorization: `Bearer ${token}` } : {}),
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const json = response.status === 204 ? null : await response.json().catch(() => null);
  return { status: response.status, body: json };
}

const fieldsOf = (entity: string): Field[] => entities.find((e) => e.name === entity)?.fields ?? [];

async function given(entity: string, state: Values): Promise<string> {
  const { body } = await call("POST", "/_spec/given", { entity, state, fields: fieldsOf(entity) });
  return body.id;
}

// @HINT: Inputs that the specification does not model, but that the real API needs.
const fillers: Record<string, () => Promise<Values>> = {
  AllocateAssignment: async () => ({
    rider_id: await given("Rider", {}),
    vehicle_id: await given("Tricycle", {}),
  }),
  RegisterTricycle: async () => ({
    license_plate_number: `ABC-${100 + Math.floor(Math.random() * 899)}RT`,
    fuel_type: "diesel",
  }),
};

export const driver: Driver = {
  async execute({ behaviour, actor, given: state, input }) {
    const model = behaviours.find((b) => b.name === behaviour)!;
    if (!model.http) throw new Error(`${behaviour} has no http binding`);

    // 1. Set up the toy
    const id = state === null ? null : await given(model.entity, state);

    // 2. Ask the robot, as `actor`, through the REAL route
    const token = actor ? (await call("POST", "/_spec/actor", { role: actor })).body.token : undefined;
    const body: Values = { ...(await fillers[behaviour]?.()), ...input };
    for (const field of model.fields) {
      if (field.kind === "instant" && body[field.name] != null) {
        body[field.name] = new Date(body[field.name] as number).toISOString();
      }
    }
    const path = model.http.path.replace(/\{[^}]+\}/, String(id));
    const response = await call(model.http.method, path, body, token);

    if ([403, 409, 422].includes(response.status)) {
      return { accepted: false, reason: response.body?.rule ?? String(response.status) };
    }
    if (response.status >= 300) {
      throw new Error(`${behaviour}: unexpected ${response.status} ${JSON.stringify(response.body)}`);
    }

    // 3. Look at what happened
    const created = id ?? response.body?.id; // @NOTE: Or `response.body.data.id`, if you use API resources.
    const read = await call("POST", "/_spec/read", { entity: model.entity, id: created, fields: fieldsOf(model.entity) });
    return { accepted: true, state: read.body.state };
  },
};