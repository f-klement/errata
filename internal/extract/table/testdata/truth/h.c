#include <stdio.h>
#include <string.h>
#include <pwd.h>
#include <grp.h>
#include <netdb.h>
#include <arpa/inet.h>
#ifdef WITH_MOUNT
#include <libmount/libmount.h>
static int errcb(struct libmnt_table *tb, const char *f, int line) { printf("error %d\n", line); return 1; }
#endif
#ifdef WITH_EXPORTS
#include "nfslib.h"
#include "exportfs.h"
#endif
/* A string as = and its bytes in hex, NULL as an empty one. */
static void hex(const char *s){ printf(" ="); if(!s) return; for(;*s;s++) printf("%02x",(unsigned char)*s); }
int main(int argc,char**argv){
  if(!strcmp(argv[1],"passwd")){FILE*f=fopen(argv[2],"r");struct passwd*p;
    while((p=fgetpwent(f))){printf("row");hex(p->pw_name);hex(p->pw_passwd);printf(" %u %u",p->pw_uid,p->pw_gid);hex(p->pw_gecos);hex(p->pw_dir);hex(p->pw_shell);printf("\n");}}
  else if(!strcmp(argv[1],"group")){FILE*f=fopen(argv[2],"r");struct group*g;
    while((g=fgetgrent(f))){printf("row");hex(g->gr_name);hex(g->gr_passwd);printf(" %u",g->gr_gid);for(char**m=g->gr_mem;*m;m++)hex(*m);printf("\n");}}
  else if(!strcmp(argv[1],"hosts")){struct hostent*h;char a[64];sethostent(0);
    while((h=gethostent())){inet_ntop(h->h_addrtype,h->h_addr_list[0],a,sizeof a);printf("row %s",a);hex(h->h_name);for(char**m=h->h_aliases;*m;m++)hex(*m);printf("\n");}}
#ifdef WITH_MOUNT
  else if(!strcmp(argv[1],"fstab")){struct libmnt_table*tb=mnt_new_table();struct libmnt_iter*it=mnt_new_iter(MNT_ITER_FORWARD);struct libmnt_fs*fs;
    mnt_table_set_parser_errcb(tb,errcb);mnt_table_parse_fstab(tb,argv[2]);
    while(mnt_table_next_fs(tb,it,&fs)==0){printf("row");hex(mnt_fs_get_source(fs));hex(mnt_fs_get_target(fs));hex(mnt_fs_get_fstype(fs));hex(mnt_fs_get_options(fs));printf(" %d %d\n",mnt_fs_get_freq(fs),mnt_fs_get_passno(fs));}}
#endif
#ifdef WITH_EXPORTS
  else if(!strcmp(argv[1],"exports")){struct exportent*e;setexportent(argv[2],"r");
    while((e=getexportent(0))!=NULL){printf("row");hex(e->e_path);hex(e->e_hostname);printf(" %x\n",e->e_flags);}
    endexportent();}
#endif
  return 0;}
