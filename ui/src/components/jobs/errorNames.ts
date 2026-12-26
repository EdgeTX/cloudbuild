// Why a build failed, see ClassifyBuildError on the server side.
const ERROR_NAMES: Record<string, string> = {
  too_big: "Too big for the radio",
  compile_error: "Doesn't compile",
  link_error: "Doesn't link",
  timeout: "Took too long",
  source_missing: "Source not found",
  download: "Download failed",
  disk_full: "Disk full",
  out_of_memory: "Out of memory",
  storage: "Storing failed",
  internal: "Internal error",
  other: "Unknown reason",
};

export { ERROR_NAMES };
