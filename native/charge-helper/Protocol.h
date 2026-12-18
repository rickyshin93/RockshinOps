#import <Foundation/Foundation.h>
#import <Security/Security.h>
#import <CommonCrypto/CommonDigest.h>
#import <xpc/xpc.h>

#define ROC_APP_ID "dev.rockshinops.desktop"
#define ROC_CHARGE_ID ROC_APP_ID ".charge"

#include "Result.h"

// Pin the peer to this process's signing leaf, including for a local, self-signed
// build without a team ID. The XPC runtime checks the actual sender on every message.
static NSString *rocPeerRequirement(NSString *identifier) {
    SecCodeRef code = NULL;
    if (SecCodeCopySelf(kSecCSDefaultFlags, &code) != errSecSuccess) return nil;
    CFDictionaryRef info = NULL;
    OSStatus status = SecCodeCopySigningInformation((SecStaticCodeRef)code, kSecCSSigningInformation, &info);
    CFRelease(code);
    if (status != errSecSuccess) return nil;
    NSArray *chain = ((__bridge NSDictionary *)info)[(__bridge NSString *)kSecCodeInfoCertificates];
    SecCertificateRef leaf = (__bridge SecCertificateRef)chain.firstObject;
    CFDataRef data = leaf ? SecCertificateCopyData(leaf) : NULL;
    CFRelease(info);
    if (!data) return nil;
    // Code signing's certificate H"..." syntax takes the leaf's SHA-1 fingerprint.
    unsigned char digest[CC_SHA1_DIGEST_LENGTH];
    CC_SHA1(CFDataGetBytePtr(data), (CC_LONG)CFDataGetLength(data), digest);
    CFRelease(data);
    NSMutableString *hex = [NSMutableString string];
    for (unsigned i = 0; i < sizeof digest; i++) [hex appendFormat:@"%02x", digest[i]];
    return [NSString stringWithFormat:@"identifier \"%@\" and certificate leaf = H\"%@\"", identifier, hex];
}
