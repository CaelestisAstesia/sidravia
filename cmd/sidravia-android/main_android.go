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
	generation string
	serveLocal func(context.Context, transport.Connection)
	frames     map[int64]*localFrames
}

var owner struct {
	sync.Mutex
	next int64
	runs map[int64]*coreRun
}

func utf8(env *C.JNIEnv, value C.jstring) string {
	data := C.utf8(env, value)
	if data == nil {
		return ""
	}
	defer C.release_utf8(env, value, data)
	return C.GoString(data)
}

//export Java_io_github_astesia_sidravia_CoreService_reserveCore
func Java_io_github_astesia_sidravia_CoreService_reserveCore(env *C.JNIEnv, obj C.jobject) C.jlong {
	owner.Lock()
	defer owner.Unlock()
	owner.next++
	if owner.runs == nil {
		owner.runs = make(map[int64]*coreRun)
	}
	ctx, cancel := context.WithCancel(context.Background())
	owner.runs[owner.next] = &coreRun{ctx: ctx, cancel: cancel, frames: make(map[int64]*localFrames)}
	return C.jlong(owner.next)
}

//export Java_io_github_astesia_sidravia_CoreService_startCore
func Java_io_github_astesia_sidravia_CoreService_startCore(env *C.JNIEnv, obj C.jobject, id C.jlong, directory, iface, address C.jstring, prefix C.jint) C.jstring {
	ip, err := netip.ParseAddr(utf8(env, address))
	if err != nil || !ip.Is4() || prefix < 0 || prefix > 32 {
		return 0
	}
	options := daemon.AndroidOptions{
		Directory: utf8(env, directory), Interface: utf8(env, iface),
		Address: netip.PrefixFrom(ip, int(prefix)), Version: ProductVersion, BuildID: BuildID,
	}
	owner.Lock()
	running := owner.runs[int64(id)]
	if running == nil || running.done != nil || running.ctx.Err() != nil {
		owner.Unlock()
		return 0
	}
	done := make(chan struct{})
	running.done = done
	owner.Unlock()
	ready := make(chan daemon.AndroidReady, 1)
	go func() {
		defer close(done)
		defer running.cancel()
		_ = daemon.RunAndroid(running.ctx, options, ready)
	}()
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	select {
	case response := <-ready:
		owner.Lock()
		if running.ctx.Err() != nil {
			owner.Unlock()
			return 0
		}
		running.generation = response.Generation
		running.serveLocal = response.ServeLocal
		owner.Unlock()
		text := C.CString(response.Bootstrap)
		defer C.free(unsafe.Pointer(text))
		return C.local_string(env, text)
	case <-done:
	case <-running.ctx.Done():
	case <-timer.C:
		running.cancel()
	}
	return 0
}

//export Java_io_github_astesia_sidravia_CoreService_awaitCore
func Java_io_github_astesia_sidravia_CoreService_awaitCore(env *C.JNIEnv, obj C.jobject, id C.jlong) {
	awaitCore(int64(id))
}

func awaitCore(id int64) {
	owner.Lock()
	var done <-chan struct{}
	if running := owner.runs[id]; running != nil {
		done = running.done
	}
	owner.Unlock()
	if done != nil {
		<-done
	}
}

//export Java_io_github_astesia_sidravia_CoreService_stopCore
func Java_io_github_astesia_sidravia_CoreService_stopCore(env *C.JNIEnv, obj C.jobject, id C.jlong) {
	cancelCore(int64(id))
}

func cancelCore(id int64) {
	owner.Lock()
	defer owner.Unlock()
	if running := owner.runs[id]; running != nil {
		running.cancel()
	}
}

//export Java_io_github_astesia_sidravia_CoreService_releaseCore
func Java_io_github_astesia_sidravia_CoreService_releaseCore(env *C.JNIEnv, obj C.jobject, id C.jlong) {
	key := int64(id)
	cancelCore(key)
	awaitCore(key)
	owner.Lock()
	delete(owner.runs, key)
	owner.Unlock()
}

func main() {}
