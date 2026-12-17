# Register the worker after Audacity declares its engine targets.
cmake_language(DEFER CALL include "${AUDACITY_PROJECT_WORKER_DIR}/target.cmake")
