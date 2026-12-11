//go:build cgo

package main

/*
#include <jni.h>
#include <stdlib.h>
static const char *utf8(JNIEnv *env, jstring value) {
	return (*env)->GetStringUTFChars(env, value, NULL);
}
static void release_utf8(JNIEnv *env, jstring value, const char *buffer) {
	(*env)->ReleaseStringUTFChars(env, value, buffer);
}
static jstring local_string(JNIEnv *env, const char *value) {
	return (*env)->NewStringUTF(env, value);
}
*/
import "C"

import (
	"context"
	"net/netip"
	"sync"
	"time"
	"unsafe"

	"sidravia/internal/daemon"
	"sidravia/internal/ipc/transport"
)

var (
	ProductVersion = "0.8.0-android-probe"
	BuildID        = "android-probe"
)

type coreRun struct {
	ctx        context.Context
	cancel     context.CancelFunc
	done       chan struct{}
	serveLocal func(context.Context, transport.Connection)
	frames     map[int64]*localFrames
}

var owner struct {
	sync.Mutex
	runtime *coreRun
}

func utf8(env *C.JNIEnv, value C.jstring) string {
	data := C.utf8(env, value)
	if data == nil {
		return ""
	}
	defer C.release_utf8(env, value, data)
	return C.GoString(data)
}

//export Java_io_github_astesia_sidravia_CoreService_startCore
func Java_io_github_astesia_sidravia_CoreService_startCore(env *C.JNIEnv, obj C.jobject, directory, iface, address C.jstring, prefix C.jint) C.jstring {
	ip, err := netip.ParseAddr(utf8(env, address))
	if err != nil || !ip.Is4() || prefix < 0 || prefix > 32 {
		return 0
	}
	options := daemon.AndroidOptions{
		Directory: utf8(env, directory), Interface: utf8(env, iface),
		Address: netip.PrefixFrom(ip, int(prefix)), Version: ProductVersion, BuildID: BuildID,
	}
	owner.Lock()
	if owner.runtime != nil {
		owner.Unlock()
		return 0
	}
	ctx, cancel := context.WithCancel(context.Background())
	running := &coreRun{ctx: ctx, cancel: cancel, done: make(chan struct{}), frames: make(map[int64]*localFrames)}
	owner.runtime = running
	owner.Unlock()
	ready := make(chan daemon.AndroidReady, 1)
	go func() {
		defer close(running.done)
		defer cancel()
		_ = daemon.RunAndroid(ctx, options, ready)
	}()
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	select {
	case response := <-ready:
		owner.Lock()
		running.serveLocal = response.ServeLocal
		owner.Unlock()
		text := C.CString(response.Bootstrap)
		defer C.free(unsafe.Pointer(text))
		return C.local_string(env, text)
	case <-running.done:
	case <-timer.C:
		cancel()
	}
	return 0
}

//export Java_io_github_astesia_sidravia_CoreService_awaitCore
func Java_io_github_astesia_sidravia_CoreService_awaitCore(env *C.JNIEnv, obj C.jobject) {
	owner.Lock()
	running := owner.runtime
	owner.Unlock()
	if running == nil {
		return
	}
	<-running.done
	owner.Lock()
	if owner.runtime == running {
		owner.runtime = nil
	}
	owner.Unlock()
}

//export Java_io_github_astesia_sidravia_CoreService_stopCore
func Java_io_github_astesia_sidravia_CoreService_stopCore(env *C.JNIEnv, obj C.jobject) {
	owner.Lock()
	defer owner.Unlock()
	if owner.runtime != nil {
		owner.runtime.cancel()
	}
}

func main() {}
