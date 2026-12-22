<?php

use App\Http\Controllers\SpecHarnessController;
use Illuminate\Support\Facades\Route;

Route::post('/actor', [SpecHarnessController::class, 'actor']);
Route::post('/given', [SpecHarnessController::class, 'given']);
Route::post('/read', [SpecHarnessController::class, 'read']);