SPEC_HARNESS=true APP_ENV=testing php artisan serve

cd verification && SPEC_DRIVER=./http-driver.ts SPEC_RUNS=20 npm test

# How the laravel app should respond, so the http-driver understands it:

# - 403 for the wrong actor
# - 409 with { "rule": "is_off_the_road" } when a requires rule fails
# - 422 for bad input