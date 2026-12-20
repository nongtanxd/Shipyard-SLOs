# Firmware toolchain image: everything needed to build and test the STM32 oscilloscope
# firmware without STM32CubeIDE.
#   - arm-none-eabi-gcc + newlib (nano.specs)  -> builds the .elf/.bin
#   - gcc, clang, python3                       -> runs the host test suites (tests/run_all.py)
FROM debian:bookworm-slim

RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      gcc-arm-none-eabi libnewlib-arm-none-eabi binutils-arm-none-eabi \
      gcc clang libc6-dev python3 git ca-certificates \
 && rm -rf /var/lib/apt/lists/*

# Run as a normal user; the tests write their scratch output under $HOME.
RUN useradd --create-home --uid 1000 builder
USER builder
WORKDIR /work

COPY fw_build.py /usr/local/bin/fw_build.py
ENTRYPOINT ["python3", "/usr/local/bin/fw_build.py"]
