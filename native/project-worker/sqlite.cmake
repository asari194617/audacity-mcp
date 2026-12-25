function(sqlite_resolve_override mode local_path os arch version config)
    # Keep the audited upstream source tree intact and reuse its build recipe.
    set(upstream_recipe "${EXTDEPS_DIR}/recipes/sqlite")
    set(recipe "${CMAKE_BINARY_DIR}/audacity-tools-sqlite-recipe")
    configure_file("${CMAKE_CURRENT_FUNCTION_LIST_DIR}/sqlite-spec.cmake" "${recipe}/spec.cmake" COPYONLY)
    configure_file("${upstream_recipe}/build.cmake" "${recipe}/build.cmake" COPYONLY)
    file(READ "${upstream_recipe}/CMakeLists.txt.in" template)
    # Keep SQLite's default expression-depth limit for project databases.
    string(REPLACE "    SQLITE_MAX_EXPR_DEPTH=0\n" "" template "${template}")
    file(WRITE "${recipe}/CMakeLists.txt.in" "${template}")

    build_dep(NAME sqlite RECIPE_DIR "${recipe}" OS "${os}" ARCH "${arch}"
        CONFIG "${config}" WORK "${local_path}/work" INSTALL_DIR "${local_path}")
    file(REMOVE "${local_path}/.prebuilt")
    _extdeps_resolve_installed(sqlite "${local_path}" "${os}" "${config}")
endfunction()
