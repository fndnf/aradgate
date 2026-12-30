cmake_minimum_required(VERSION 3.20)
project(aradgate_assist C)

set(CMAKE_C_STANDARD 11)

if(WIN32)
    # The client is a 32-bit DNF.exe, which cannot load an x64 DLL.
    if(NOT CMAKE_SIZEOF_VOID_P EQUAL 4)
        message(FATAL_ERROR "ijl15.dll must be built for 32-bit x86")
    endif()
    add_library(ijl15 SHARED
        src/config_ini.c
        src/dllmain.c
        src/extension.c
        src/features_0725.c
        src/host_redirect.c
        src/iat_hook.c
        src/memory_patch.c
        src/pvf_crypto.c
        src/wine_compat.c
        src/wine_present.c
        ijl15.def
    )
    target_compile_options(ijl15 PRIVATE -Wall -Wextra -Werror)
    set_target_properties(ijl15 PROPERTIES PREFIX "" OUTPUT_NAME "ijl15" SUFFIX ".dll")

    enable_testing()
    add_executable(test_hooks src/iat_hook.c src/pvf_crypto.c tests/test_hooks_win32.c)
    target_include_directories(test_hooks PRIVATE src)
    target_compile_options(test_hooks PRIVATE -Wall -Wextra -Werror)
    target_link_libraries(test_hooks PRIVATE ijl15 ws2_32)
    add_test(NAME test_hooks COMMAND test_hooks)
else()
    enable_testing()
    add_executable(test_assist
        src/config_ini.c
        src/extension.c
        src/host_redirect.c
        src/pvf_crypto.c
        tests/test_assist.c
    )
    target_include_directories(test_assist PRIVATE src)
    target_compile_options(test_assist PRIVATE -Wall -Wextra -Werror)
    add_test(NAME test_assist COMMAND test_assist)
endif()
