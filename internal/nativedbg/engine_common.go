package nativedbg

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/binsym"
)

var debugLog = os.Getenv("ATLAS_NATIVE_DEBUG") != ""

type nativeModule struct {
	base uint64
	size uint64
	path string
}

type engineBP struct {
	id              int
	file            string
	line            int
	actualLine      int
	runtimeAddr     uint64
	origByte        byte
	origData        []byte
	written         bool
	temp            bool
	removeAfterStep bool
	internalEntry   bool
	condition       string
	hitCondition    string
	logMessage      string
	hits            int
}

type goFrame struct {
	id       int
	pc       uint64
	linkPC   uint64
	rsp      uint64
	rbp      uint64
	cfa      uint64
	regs     map[int]uint64 // DWARF register numbers
	funcName string
	file     string
	line     int
	threadID uint32
	mainSym  bool
	sym      *binsym.BinarySymbolizer

	fv *binsym.FrameVars
}

type stepState struct {
	mode         goResumeMode
	single       bool
	autoContinue bool
	file         string
	line         int
	funcName     string
	startRSP     uint64
	returnAddr   uint64
	returnBP     *engineBP
}

type stopSnap struct {
	threadID    uint32
	reason      string
	description string
	text        string
	threads     []uint32
	frames      map[uint32][]*goFrame
	goFrames    map[int64][]*goFrame
	frameByID   map[int]*goFrame
	nextFrameID int
	scopeVars   map[int][]VariableInfo
	nextRef     int
}

type locInfo struct {
	funcName string
	file     string
	line     int
}

func samePathText(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}
