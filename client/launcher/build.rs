use std::{env, path::PathBuf, process::Command};

fn main() {
    println!("cargo:rerun-if-changed=resources/launcher.rc");
    println!("cargo:rerun-if-changed=resources/launcher.manifest");
    println!("cargo:rerun-if-changed=resources/launcher.ico");
    println!("cargo:rerun-if-env-changed=ARADGATE_REQUIRE_RESOURCES");

    if env::var("CARGO_CFG_TARGET_OS").as_deref() != Ok("windows") {
        return;
    }

    let arch = env::var("CARGO_CFG_TARGET_ARCH").unwrap();
    let windres = format!("{arch}-w64-mingw32-windres");
    let object = PathBuf::from(env::var("OUT_DIR").unwrap()).join("launcher.res.o");

    let result = Command::new(&windres)
        .args([
            "-I",
            "resources",
            "-i",
            "resources/launcher.rc",
            "-O",
            "coff",
            "-o",
        ])
        .arg(&object)
        .status();

    match result {
        Ok(status) if status.success() => {
            println!("cargo:rustc-link-arg-bins={}", object.display());
        }
        other => {
            let message = format!("{windres} did not produce the resource object: {other:?}");
            if env::var("ARADGATE_REQUIRE_RESOURCES").as_deref() == Ok("1") {
                panic!("{message}");
            }
            println!("cargo:warning={message}; building without manifest");
        }
    }
}
