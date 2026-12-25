cmake_minimum_required(VERSION 3.24)
project(audacity-project-worker LANGUAGES C CXX)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_INCLUDE_CURRENT_DIR ON)

set(AUDACITY_SOURCE_DIR "" CACHE PATH "Path to the pinned Audacity source tree")
set(AUDACITY_PROJECT_WORKER_DIR "${CMAKE_CURRENT_LIST_DIR}")
set(AUDACITY_ROOT "${AUDACITY_SOURCE_DIR}/au3")
set(MUSE_FRAMEWORK_PATH "${AUDACITY_SOURCE_DIR}/muse")
set(MUSE_FRAMEWORK_SRC_PATH "${MUSE_FRAMEWORK_PATH}/framework")
set(FETCHCONTENT_BASE_DIR "${PROJECT_BINARY_DIR}/_deps")
set(FETCHCONTENT_QUIET OFF)

list(PREPEND CMAKE_MODULE_PATH
    "${AUDACITY_SOURCE_DIR}"
    "${AUDACITY_SOURCE_DIR}/buildscripts/cmake"
    "${MUSE_FRAMEWORK_PATH}/buildscripts/cmake"
    "${MUSE_FRAMEWORK_SRC_PATH}/cmake"
)
include(GetPlatformInfo)
include(version)
set(worker_deployment_target "${CMAKE_OSX_DEPLOYMENT_TARGET}")
include(SetupBuildEnvironment)
if(APPLE)
    set(CMAKE_OSX_DEPLOYMENT_TARGET "${worker_deployment_target}")
endif()
add_compile_definitions(INSTALL_PREFIX="${CMAKE_INSTALL_PREFIX}")

find_package(Qt6 6.8 REQUIRED COMPONENTS Core)

# The worker and AU3 strings use Qt Core directly. The Muse global library
# provides its portable types and services without its desktop and QML code.
set(MUSE_QT_SUPPORT OFF)
set(GLOBAL_NO_INTERNAL ON)
set(MUSE_MODULE_GLOBAL ON)
set(MUSE_THREADS_SUPPORT ON)
include(MuseSetupConfiguration)

set(AU_USE_PORTMIXER ON)
set(AU_USE_SBSMS ON)
set(AU_USE_SOUNDTOUCH ON)
set(EXTDEPS_DIR "${AUDACITY_SOURCE_DIR}/muse_deps")
set(LOCAL_ROOT_PATH "${FETCHCONTENT_BASE_DIR}")
include("${EXTDEPS_DIR}/buildtools/manifest.cmake")
include(sqlite.cmake)
include(DependencyManifest)
include(ExtDepsManifest)
get_property(consumed GLOBAL PROPERTY EXTDEPS_CONSUMED)
foreach(dependency IN LISTS consumed)
    if(IS_DIRECTORY "${LOCAL_ROOT_PATH}/${dependency}/lib")
        list(APPEND CMAKE_BUILD_RPATH "${LOCAL_ROOT_PATH}/${dependency}/lib")
    endif()
endforeach()

add_subdirectory("${MUSE_FRAMEWORK_SRC_PATH}/global" muse-global)

# Keep the AU3 engine libraries used by the wrapper and its plugin registry.
# The desktop's MuseHub and network manager targets are outside this worker.
set(AU3_ALL_LIBRARIES
    au3-string-utils
    au3-strings
    au3-utility
    au3-components
    au3-basic-ui
    au3-exceptions
    au3-preferences
    au3-math
    au3-files
    au3-registries
    au3-ipc
    au3-import-export
    au3-xml
    au3-audio-devices
    au3-project
    au3-screen-geometry
    au3-project-rate
    au3-file-formats
    au3-track
    au3-transactions
    au3-sample-track
    au3-module-manager
    au3-project-history
    au3-graphics
    au3-audio-graph
    au3-tags
    au3-realtime-effects
    au3-audio-io
    au3-wave-track
    au3-wave-track-settings
    au3-wave-track-paint
    au3-track-selection
    au3-command-parameters
    au3-numeric-formats
    au3-effects
    au3-time-frequency-selection
    au3-time-track
    au3-snapping
    au3-playable-track
    au3-time-and-pitch
    au3-mixer
    au3-channel
    au3-stretching-sequence
    au3-viewport
    au3-crypto
    au3-fft
    au3-concurrency
    au3-sqlite-helpers
    au3-dynamic-range-processor
    au3-builtin-effects
    au3-label-track
    au3-wave-track-fft
    au3-sentry-reporting
    au3-project-file-io
)
include("${AUDACITY_SOURCE_DIR}/src/au3wrap/au3wrapDefs.cmake")
add_subdirectory("${AUDACITY_SOURCE_DIR}/src/au3wrap/thirdparty/pffft" au3-pffft)
add_subdirectory("${AUDACITY_SOURCE_DIR}/src/au3wrap/thirdparty/portmixer" au3-portmixer)
tft_add_to_build()
rapidjson_add_to_build()

add_library(wxBase INTERFACE)
target_link_libraries(wxBase INTERFACE wxwidgets::wxwidgets)
foreach(library IN LISTS AU3_ALL_LIBRARIES)
    add_subdirectory("${AU3_LIBRARIES}/${library}" "${library}")
endforeach()

set(project_accessor "${AUDACITY_SOURCE_DIR}/src/au3wrap/internal/au3project.cpp")
add_library(au3wrap STATIC
    "${project_accessor}"
    "${AUDACITY_SOURCE_DIR}/src/au3wrap/internal/au3projectcontext.cpp"
    "${AUDACITY_SOURCE_DIR}/src/au3wrap/internal/projectthumbnail.cpp"
    "${AUDACITY_SOURCE_DIR}/src/au3wrap/internal/trackcolor.cpp"
    "${AUDACITY_SOURCE_DIR}/src/project/projecterrors.cpp"
    "${IMPORT_EXPORT_MODULE}/mod-pcm/ExportPCM.cpp"
)
set_source_files_properties("${project_accessor}" PROPERTIES
    COMPILE_OPTIONS "-include;${AUDACITY_PROJECT_WORKER_DIR}/muse-string-compat.h"
)
target_compile_definitions(au3wrap PRIVATE ${AU3_DEF})
target_include_directories(au3wrap PRIVATE
    ${AU3_INCLUDE}
    "${AUDACITY_SOURCE_DIR}/src"
    "${MUSE_FRAMEWORK_PATH}"
    "${MUSE_FRAMEWORK_SRC_PATH}"
    "${MUSE_FRAMEWORK_SRC_PATH}/global"
)
target_link_libraries(au3wrap PUBLIC ${AU3_ALL_LIBRARIES}
    PRIVATE ${AU3_LINK} muse::global sqlite rapidjson::rapidjson
)

include(target.cmake)
