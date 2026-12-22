<?php
// app/Http/Controllers/SpecHarnessController.php

namespace App\Http\Controllers;

use App\Models\Assignment;
use App\Models\Rider;
use App\Models\Tricycle;
use App\Models\Trip;
use App\Models\User;
use BackedEnum;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Carbon;

/*!
  @INFO:

  The messenger uses these routes to set up an entity in a given state,
  to sign in as an actor, and to read an entity back. They never perform a
  behaviour; behaviours go through the real API routes.
*/
final class SpecHarnessController extends Controller
{
    private const ENTITIES = [
        'Assignment' => Assignment::class,
        'Rider' => Rider::class,
        'Tricycle' => Tricycle::class,
        'Trip' => Trip::class,
    ];

    // @HINT: POST /_spec/actor  { "role": "ACTOR_ADMIN" }
    public function actor(Request $request): JsonResponse
    {
        // @CHECK: Change this to however your app stores roles.
        $user = User::factory()->create(['role' => $request->string('role')->toString()]);

        return response()->json(['token' => $user->createToken('spec')->plainTextToken]);
    }

    // @HINT: POST /_spec/given  { "entity": "Tricycle", "state": { "state": "in_service" }, "fields": [...] }
    public function given(Request $request): JsonResponse
    {
        $class = $this->modelClass($request->string('entity')->toString());

        // @NOTE: The factory fills in whatever the specification does not care about (plate, company, ...).
        $model = $class::factory()->create(
            $this->fromSpec($request->input('state', []), $request->input('fields', []))
        );

        return response()->json(['id' => $model->getKey()], 201);
    }

    // @HINT: POST /_spec/read  { "entity": "Tricycle", "id": "...", "fields": [...] }
    public function read(Request $request): JsonResponse
    {
        $class = $this->modelClass($request->string('entity')->toString());
        $model = $class::query()->findOrFail($request->input('id'));

        $state = [];
        foreach ($request->input('fields', []) as $field) {
            $state[$field['name']] = $this->toSpec($model->getAttribute($field['name']), $field['kind']);
        }

        return response()->json(['state' => $state]);
    }

    private function modelClass(string $entity): string
    {
        abort_unless(isset(self::ENTITIES[$entity]), 404, "Unknown entity {$entity}");

        return self::ENTITIES[$entity];
    }

    // @INFO: In the specification a moment is a number (epoch milliseconds).
    private function fromSpec(array $state, array $fields): array
    {
        foreach ($fields as $field) {
            $name = $field['name'];
            if ($field['kind'] === 'instant' && isset($state[$name])) {
                $state[$name] = Carbon::createFromTimestampMs($state[$name]);
            }
        }

        return $state;
    }

    private function toSpec(mixed $value, string $kind): mixed
    {
        return match (true) {
            $value === null => null,
            $value instanceof BackedEnum => $value->value,
            $kind === 'instant' => Carbon::parse($value)->getTimestampMs(),
            $kind === 'number' => (float) $value, // @HINT: A `decimal:2` cast gives "250.00".
            $kind === 'bool' => (bool) $value,
            default => $value,
        };
    }
}