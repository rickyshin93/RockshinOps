#import "../native_darwin.m"
void rockshin_menubar_action(char *action) {}
void rockshin_menubar_image(unsigned int wid, int pid, const char *image) {}
int main(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        NSStatusItem *storage=[NSStatusBar.systemStatusBar statusItemWithLength:0];
        storage.visible=NO;
        storage.autosaveName=@"rockshinops.storage";
        NSStatusItem *charge=[NSStatusBar.systemStatusBar statusItemWithLength:0];
        charge.visible=NO;
        charge.autosaveName=@"rockshinops.charge";
        NSStatusItem *other=[NSStatusBar.systemStatusBar statusItemWithLength:0];
        other.visible=NO;
        other.autosaveName=@"RockshinOps.MenuBar.Toggle";
        NSArray *items=MBOwnItems();
        int status=items.count==2 && [items containsObject:storage] && [items containsObject:charge] && ![items containsObject:other] ? 0 : 1;
        [NSStatusBar.systemStatusBar removeStatusItem:storage];
        [NSStatusBar.systemStatusBar removeStatusItem:charge];
        [NSStatusBar.systemStatusBar removeStatusItem:other];
        if(status)fprintf(stderr,"status-window lookup did not identify the two managed items\\n");
        return status;
    }
}
