package parser

// File is one file an engine operation returns for its caller to write.
type File struct {
	// Path is slash-separated and relative to the root of the fs.FS the
	// parser was loaded from (library-relative in a library).
	Path string
	Data []byte
}
