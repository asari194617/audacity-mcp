# Audacity's resolver calls this when creating its sqlite dependency target.
include("${AUDACITY_PROJECT_WORKER_DIR}/sqlite.cmake")

# Register the worker after Audacity declares its engine targets.
cmake_language(DEFER CALL include "${AUDACITY_PROJECT_WORKER_DIR}/target.cmake")
