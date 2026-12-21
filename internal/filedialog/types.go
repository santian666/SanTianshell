package filedialog

// FileFilter defines a file type filter for open/save dialogs.
type FileFilter struct {
	DisplayName string `json:"displayName"`
	Pattern     string `json:"pattern"`
}

// OpenOptions configures file and directory open dialogs.
type OpenOptions struct {
	Title            string
	DefaultDirectory string
	DefaultFilename  string
	Filters          []FileFilter
}

// SaveOptions configures file save dialogs.
type SaveOptions struct {
	Title            string
	DefaultDirectory string
	DefaultFilename  string
	Filters          []FileFilter
}

// HelperArg is the internal CLI flag used to run the out-of-process file dialog helper.
const HelperArg = "--santianshell-file-dialog"

type dialogMode string

const (
	modeOpenFile      dialogMode = "open_file"
	modeOpenMulti     dialogMode = "open_multi"
	modeOpenDirectory dialogMode = "open_dir"
	modeSaveFile      dialogMode = "save_file"
)

type helperRequest struct {
	Mode             dialogMode   `json:"mode"`
	Title            string       `json:"title"`
	DefaultDirectory string       `json:"defaultDirectory"`
	DefaultFilename  string       `json:"defaultFilename"`
	Filters          []FileFilter `json:"filters"`
	OwnerHWND        uint64       `json:"ownerHwnd"`
	ClassicFallback  bool         `json:"classicFallback"`
}

type helperResponse struct {
	Cancelled bool     `json:"cancelled"`
	Path      string   `json:"path,omitempty"`
	Paths     []string `json:"paths,omitempty"`
	Error     string   `json:"error,omitempty"`
}
