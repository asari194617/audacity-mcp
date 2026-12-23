set(builtin_effects "${CMAKE_SOURCE_DIR}/src/effects/builtin_collection")
add_executable(audacity-project-worker
    "${AUDACITY_PROJECT_WORKER_DIR}/main.cpp"
    "${AUDACITY_PROJECT_WORKER_DIR}/labels.cpp"
    "${AUDACITY_PROJECT_WORKER_DIR}/envelope.cpp"
    "${AUDACITY_PROJECT_WORKER_DIR}/operations.cpp"
    "${AUDACITY_PROJECT_WORKER_DIR}/clip_edits.cpp"
    "${AUDACITY_PROJECT_WORKER_DIR}/protocol.cpp"
    "${AUDACITY_PROJECT_WORKER_DIR}/runtime.cpp"
    "${AUDACITY_PROJECT_WORKER_DIR}/realtime-effects.cpp"
    "${AUDACITY_PROJECT_WORKER_DIR}/snapshot.cpp"
    "${CMAKE_SOURCE_DIR}/au3/libraries/au3-wx-init/SettingsWX.cpp"
    "${builtin_effects}/basstreble/basstrebleeffect.cpp"
    "${builtin_effects}/dynamics/compressor/compressoreffect.cpp"
    "${builtin_effects}/dynamics/limiter/limitereffect.cpp"
    "${builtin_effects}/reverb/reverbeffect.cpp"
)
target_compile_definitions(audacity-project-worker PRIVATE WX_INIT_API=)
target_include_directories(audacity-project-worker PRIVATE
    "${CMAKE_SOURCE_DIR}/src"
    "${CMAKE_SOURCE_DIR}/muse"
    "${CMAKE_SOURCE_DIR}/muse/framework"
    "${CMAKE_SOURCE_DIR}/muse/framework/global"
    "${CMAKE_SOURCE_DIR}/au3/libraries"
    "${CMAKE_SOURCE_DIR}/au3/modules/import-export"
    "${builtin_effects}"
)
target_link_libraries(audacity-project-worker PRIVATE
    au3wrap au3-builtin-effects au3-project-rate au3-project-file-io au3-mixer
    muse::global Qt::Core sqlite SndFile::sndfile
)
set_target_properties(audacity-project-worker PROPERTIES
    RUNTIME_OUTPUT_DIRECTORY "${CMAKE_BINARY_DIR}/project-worker")
if(APPLE)
    target_link_options(audacity-project-worker PRIVATE -Wl,-dead_strip_dylibs -Wl,-headerpad_max_install_names)
endif()
