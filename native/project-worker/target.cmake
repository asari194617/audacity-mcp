add_executable(audacity-project-worker
    "${AUDACITY_PROJECT_WORKER_DIR}/main.cpp"
    "${CMAKE_SOURCE_DIR}/au3/libraries/au3-wx-init/SettingsWX.cpp"
)
target_compile_definitions(audacity-project-worker PRIVATE WX_INIT_API=)
target_include_directories(audacity-project-worker PRIVATE
    "${CMAKE_SOURCE_DIR}/src"
    "${CMAKE_SOURCE_DIR}/muse"
    "${CMAKE_SOURCE_DIR}/muse/framework"
    "${CMAKE_SOURCE_DIR}/muse/framework/global"
    "${CMAKE_SOURCE_DIR}/au3/libraries"
    "${CMAKE_SOURCE_DIR}/au3/modules/import-export"
)
target_link_libraries(audacity-project-worker PRIVATE
    au3wrap au3-project-rate au3-project-file-io
    muse::global Qt::Core sqlite SndFile::sndfile
)
set_target_properties(audacity-project-worker PROPERTIES
    RUNTIME_OUTPUT_DIRECTORY "${CMAKE_BINARY_DIR}/project-worker")
if(APPLE)
    target_link_options(audacity-project-worker PRIVATE -Wl,-dead_strip_dylibs -Wl,-headerpad_max_install_names)
endif()
