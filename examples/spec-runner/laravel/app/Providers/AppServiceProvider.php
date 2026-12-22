<?php

namespace App\Providers;

use Illuminate\Support\ServiceProvider;
use Illuminate\Support\Facades\Route;

class AppServiceProvider extends ServiceProvider
{
    /**
     * Register any application services.
     */
    public function register(): void
    {
        //
    }

    /**
     * Bootstrap any application services.
     */
    public function boot(): void
    {
        /*!
            @NOTE:

            These routes can write anything to the database, so they must NEVER be
            reachable in production. Both checks have to pass.
        */
        if ($this->app->environment(['testing']) && env('SPEC_HARNESS') === 'true') {
            Route::prefix('_spec')->middleware('api')->group(base_path('routes/spec.php'));
        }
    }
}