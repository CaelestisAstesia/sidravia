//go:build cgo

package main

/*
#include <jni.h>
static jsize frame_size(JNIEnv *env, jbyteArray value) {
	return (*env)->GetArrayLength(env, value);
}
static void copy_frame(JNIEnv *env, jbyteArray value, jbyte *data, jsize size) {
	(*env)->GetByteArrayRegion(env, value, 0, size, data);
}
static jbyteArray make_frame(JNIEnv *env, const jbyte *data, jsize size) {
	jbyteArray frame = (*env)->NewByteArray(env, size);
	if (frame != NULL)
		(*env)->SetByteArrayRegion(env, frame, 0, size, data);
	return frame;
}
*/
import "C"

import (
	"bytes"
	"context"
	"errors"
	"sync/atomic"
	"unsafe"

	"sidravia/internal/ipc/contract"
)

var nextLocalID atomic.Int64

type localFrames struct {
	ctx      context.Context
	cancel   context.CancelFunc
	requests chan []byte
	replies  chan []byte
}

func (frames *localFrames) Read(ctx context.Context, limit int64) ([]byte, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-frames.ctx.Done():
		return nil, frames.ctx.Err()
	case frame := <-frames.requests:
		if int64(len(frame)) > limit {
			return nil, errors.New("Android IPC request exceeds the frame limit")
		}
		return frame, nil
	}
}

func (frames *localFrames) Write(ctx context.Context, frame []byte) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-frames.ctx.Done():
		return frames.ctx.Err()
	case frames.replies <- bytes.Clone(frame):
		return nil
	}
}

func (frames *localFrames) Close() error {
	frames.cancel()
	return nil
}

func currentFrames(run, id int64) *localFrames {
	owner.Lock()
	defer owner.Unlock()
	running := owner.runs[run]
	if running == nil {
		return nil
	}
	return running.frames[id]
}

//export Java_io_github_astesia_sidravia_CoreService_openNativeFrames
func Java_io_github_astesia_sidravia_CoreService_openNativeFrames(env *C.JNIEnv, obj C.jobject, run C.jlong, generation C.jstring) C.jlong {
	if generation == 0 {
		return 0
	}
	token := utf8(env, generation)
	owner.Lock()
	running := owner.runs[int64(run)]
	if running == nil || running.serveLocal == nil || running.ctx.Err() != nil || token != running.generation {
		owner.Unlock()
		return 0
	}
	id := nextLocalID.Add(1)
	ctx, cancel := context.WithCancel(running.ctx)
	frames := &localFrames{ctx: ctx, cancel: cancel, requests: make(chan []byte), replies: make(chan []byte)}
	serveLocal := running.serveLocal
	running.frames[id] = frames
	owner.Unlock()
	go func() {
		serveLocal(ctx, frames)
		frames.Close()
		owner.Lock()
		delete(running.frames, id)
		owner.Unlock()
	}()
	return C.jlong(id)
}

//export Java_io_github_astesia_sidravia_CoreService_sendNativeFrame
func Java_io_github_astesia_sidravia_CoreService_sendNativeFrame(env *C.JNIEnv, obj C.jobject, run, id C.jlong, value C.jbyteArray) C.jboolean {
	frames := currentFrames(int64(run), int64(id))
	if frames == nil || value == 0 {
		return 0
	}
	size := C.frame_size(env, value)
	if size <= 0 || int64(size) > contract.StateFrameLimit {
		return 0
	}
	frame := make([]byte, int(size))
	C.copy_frame(env, value, (*C.jbyte)(unsafe.Pointer(&frame[0])), size)
	select {
	case <-frames.ctx.Done():
		return 0
	case frames.requests <- frame:
		return 1
	}
}

//export Java_io_github_astesia_sidravia_CoreService_receiveNativeFrame
func Java_io_github_astesia_sidravia_CoreService_receiveNativeFrame(env *C.JNIEnv, obj C.jobject, run, id C.jlong) C.jbyteArray {
	frames := currentFrames(int64(run), int64(id))
	if frames == nil {
		return 0
	}
	select {
	case <-frames.ctx.Done():
		return 0
	case frame := <-frames.replies:
		if len(frame) == 0 {
			return 0
		}
		return C.make_frame(env, (*C.jbyte)(unsafe.Pointer(&frame[0])), C.jsize(len(frame)))
	}
}

//export Java_io_github_astesia_sidravia_CoreService_closeNativeFrames
func Java_io_github_astesia_sidravia_CoreService_closeNativeFrames(env *C.JNIEnv, obj C.jobject, run, id C.jlong) {
	if frames := currentFrames(int64(run), int64(id)); frames != nil {
		frames.Close()
	}
}
